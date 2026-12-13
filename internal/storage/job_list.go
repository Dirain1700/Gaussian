package storage

import (
	"context"

	"gaussian/internal/jobs"
	"github.com/jackc/pgx/v5"
)

// ListJobs pages by the last visible job, not by its position in a changing list.
func (s *Store) ListJobs(ctx context.Context, state string, before *string, limit int) ([]jobs.ListEntry, error) {
	rows, err := s.pool.Query(ctx, `
		WITH page AS (
			SELECT id, draft_id, created_at, state, confirmation
			FROM gaussian_jobs
			WHERE ($1 = '' OR state = $1)
				AND ($2::uuid IS NULL OR (created_at, id) < (
					SELECT created_at, id FROM gaussian_jobs WHERE id = $2
				))
			ORDER BY created_at DESC, id DESC
			LIMIT $3
		)
		SELECT p.id::text, p.created_at, p.state,
			coalesce(d.preview #>> '{original,name}', ''),
			coalesce(d.preview #>> '{conditions,title}', ''),
			coalesce(d.preview #>> '{conditions,stage}', ''),
			coalesce((p.confirmation #>> '{effective_resources,cores}')::int, 0),
			coalesce(nullif((p.confirmation #>> '{effective_resources,engine_threads}')::int, 0),
				(p.confirmation #>> '{effective_resources,cores}')::int, 0),
			coalesce((p.confirmation #>> '{effective_resources,job_memory_mib}')::int, 0),
			coalesce((d.preview #>> '{conditions,scan,steps}')::int + 1, 0),
			CASE WHEN d.preview #>> '{conditions,stage}' = 'scan'
				THEN (SELECT count(*)::int FROM gaussian_scan_points WHERE job_id = p.id)
				ELSE 0 END
		FROM page p JOIN gaussian_drafts d ON d.id = p.draft_id
		ORDER BY p.created_at DESC, p.id DESC`, state, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (item jobs.ListEntry, err error) {
		err = row.Scan(&item.ID, &item.Created, &item.State, &item.Filename, &item.Title, &item.Stage,
			&item.Cores, &item.EngineThreads, &item.MemoryMiB, &item.ScanTotal, &item.ScanCompleted)
		return
	})
}
