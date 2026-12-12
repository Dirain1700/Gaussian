package storage

import (
	"context"
	"errors"
	"fmt"
	"gaussian/internal/jobs"
	"github.com/jackc/pgx/v5"
)

// Next serializes short claim transactions, not the calculation. Return the active
// run first so restarting a supervisor never re-executes an uncertain stage.
func (s *Store) Next(ctx context.Context, owner string, budget jobs.Resources) (w jobs.Work, resume bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return w, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1847719021)"); err != nil {
		return w, false, err
	}
	var state string
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.state,coalesce(j.run_id::text,''),coalesce(j.execution_owner,''),j.calculation,j.calculation_sha256,j.confirmation,d.preview->'conditions'->>'stage'
 FROM gaussian_jobs j JOIN gaussian_drafts d ON d.id=j.draft_id WHERE j.state IN ('running','queued')
 ORDER BY (j.state='running') DESC,j.created_at,j.id LIMIT 1 FOR UPDATE OF j`).Scan(&w.ID, &state, &w.RunID, &w.Owner, &w.Calculation, &w.Hash, &w.Confirmation, &w.Stage)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, false, nil
	}
	if err != nil {
		return w, false, err
	}
	resume = state == "running"
	if resume && w.Owner != owner {
		return jobs.Work{}, false, errors.New("active run belongs to another worker directory or host")
	}
	if !resume {
		r := w.Confirmation.Resources
		if r.Cores > budget.Cores || r.MemoryMiB > budget.MemoryMiB || r.InternalMiB > budget.InternalMiB {
			return jobs.Work{}, false, fmt.Errorf("queued job %s exceeds current worker budget; retaining confirmed settings", w.ID)
		}
		err = tx.QueryRow(ctx, `UPDATE gaussian_jobs SET state='running',started_at=now(),run_id=gen_random_uuid(),execution_owner=$2 WHERE id=$1 RETURNING run_id::text`, w.ID, owner).Scan(&w.RunID)
		if err != nil {
			return w, false, err
		}
	}
	return w, resume, tx.Commit(ctx)
}
func (s *Store) Finish(ctx context.Context, w jobs.Work, out jobs.Outcome) error {
	tag, err := s.pool.Exec(ctx, `UPDATE gaussian_jobs SET state=$3,finished_at=now(),outcome=$4 WHERE id=$1 AND run_id=$2 AND state='running'`, w.ID, w.RunID, out.State, out)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("run no longer owns job")
	}
	return err
}
