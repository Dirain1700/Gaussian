package storage

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gaussian/internal/jobs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, url string) (*Store, error) {
	if url == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	cfg.MaxConns = 3
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("cannot initialize PostgreSQL pool")
	}
	return &Store{p}, nil
}
func (s *Store) Close() { s.pool.Close() }
func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) Save(ctx context.Context, d *jobs.Draft, raw []byte) error {
	return s.pool.QueryRow(ctx, `INSERT INTO gaussian_drafts(expires_at,original,preview) VALUES($1,$2,$3) RETURNING id::text`, d.Expires, raw, d).Scan(&d.ID)
}
func (s *Store) Get(ctx context.Context, id string) (jobs.Draft, error) {
	var d jobs.Draft
	var jobID *string
	var expired bool
	err := s.pool.QueryRow(ctx, `SELECT d.preview,j.id::text,d.expires_at<=now() FROM gaussian_drafts d LEFT JOIN gaussian_jobs j ON j.draft_id=d.id WHERE d.id=$1`, id).Scan(&d, &jobID, &expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, jobs.ErrMissing
	}
	if err != nil {
		return d, err
	}
	d.ID = id
	d.JobID = jobID
	if jobID == nil && expired {
		return d, jobs.ErrExpired
	}
	d.CanSubmit = jobID == nil
	return d, nil
}
func (s *Store) Job(ctx context.Context, id string) (jobs.Receipt, error) {
	var receipt jobs.Receipt
	err := s.pool.QueryRow(ctx, `SELECT j.id::text,j.draft_id::text,j.state,j.created_at,(j.confirmation->>'time_limit_hours')::int,
        j.run_id::text,j.outcome,d.preview->'conditions'->>'stage',d.preview->'conditions'->'scan',
        COALESCE(j.confirmation->>'scan_hessian_update','')
        FROM gaussian_jobs j JOIN gaussian_drafts d ON d.id=j.draft_id WHERE j.id=$1`, id).Scan(
		&receipt.ID, &receipt.DraftID, &receipt.State, &receipt.Created, &receipt.Hours, &receipt.RunID, &receipt.Outcome,
		&receipt.Stage, &receipt.Scan, &receipt.ScanHessianUpdate)
	if errors.Is(err, pgx.ErrNoRows) {
		return receipt, jobs.ErrMissing
	}
	return receipt, err
}
func (s *Store) Submit(ctx context.Context, c jobs.Confirmation, policy string, maxHours int) (id string, created bool, err error) {
	c.Resources = c.Resources.WithDefaultThreads()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var d jobs.Draft
	var expires time.Time
	err = tx.QueryRow(ctx, `SELECT preview,expires_at FROM gaussian_drafts WHERE id=$1 FOR UPDATE`, c.DraftID).Scan(&d, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, jobs.ErrMissing
	}
	if err != nil {
		return "", false, err
	}
	if err := c.NormalizeScanHessianUpdate(d.Input.Stage); err != nil {
		return "", false, err
	}
	// A replay is resolved before checking expiration or a later policy revision.
	var previous jobs.Confirmation
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.confirmation FROM gaussian_jobs j LEFT JOIN gaussian_submissions q ON q.job_id=j.id WHERE j.draft_id=$1 OR q.idempotency_key=$2 ORDER BY (q.idempotency_key=$2) DESC NULLS LAST LIMIT 1`, c.DraftID, c.Key).Scan(&id, &previous)
	if err == nil {
		previous.Key = c.Key // The same draft with identical conditions is one registration.
		previous.Resources = previous.Resources.WithDefaultThreads()
		if previous != c {
			return "", false, jobs.ErrConflict
		}
		if err := bindSubmission(ctx, tx, c.Key, id); err != nil {
			return "", false, err
		}
		return id, false, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if !time.Now().Before(expires) {
		return "", false, jobs.ErrExpired
	}
	if d.Policy != policy || d.Policy != c.Policy || d.Revision != c.Revision ||
		c.Resources != d.Resources.WithDefaultThreads() || c.Hours < 1 || c.Hours > maxHours {
		return "", false, jobs.ErrConflict
	}
	raw, err := d.Calculation(c.ScanHessianUpdate)
	if err != nil {
		return "", false, err
	}
	confirmation, err := json.Marshal(c)
	if err != nil {
		return "", false, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO gaussian_jobs(draft_id,idempotency_key,confirmation,calculation,calculation_sha256) VALUES($1,$2,$3,$4,$5) RETURNING id::text`, c.DraftID, c.Key, confirmation, raw, fmt.Sprintf("%x", sha256.Sum256(raw))).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return "", false, jobs.ErrConflict
	}
	if err != nil {
		return "", false, err
	}
	if err := bindSubmission(ctx, tx, c.Key, id); err != nil {
		return "", false, err
	}
	return id, true, tx.Commit(ctx)
}
func (s *Store) Purge(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT id::text FROM gaussian_drafts
        WHERE expires_at<=now() AND NOT EXISTS
        (SELECT 1 FROM gaussian_jobs j WHERE j.draft_id=gaussian_drafts.id) ORDER BY expires_at
        LIMIT 200 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	// A fresh statement snapshot sees registrations that committed while locks
	// were acquired. Registered originals are never removed.
	_, err = tx.Exec(ctx, `DELETE FROM gaussian_drafts d
        WHERE id::text=ANY($1) AND NOT EXISTS
        (SELECT 1 FROM gaussian_jobs j WHERE j.draft_id=d.id)`, ids)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// bindSubmission also reserves a new key used to re-submit the same draft.
func bindSubmission(ctx context.Context, tx pgx.Tx, key, jobID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO gaussian_submissions(idempotency_key,job_id)
        VALUES($1,$2) ON CONFLICT DO NOTHING`, key, jobID)
	if err != nil {
		return err
	}
	var boundID string
	if err := tx.QueryRow(ctx, `SELECT job_id::text FROM gaussian_submissions WHERE idempotency_key=$1`, key).Scan(&boundID); err != nil {
		return err
	}
	if boundID != jobID {
		return jobs.ErrConflict
	}
	return nil
}
