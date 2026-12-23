CREATE TABLE IF NOT EXISTS gaussian_drafts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    expires_at timestamptz NOT NULL,
    original bytea NOT NULL,
    preview jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS gaussian_drafts_expiry ON gaussian_drafts(expires_at);
CREATE TABLE IF NOT EXISTS gaussian_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    draft_id uuid NOT NULL UNIQUE REFERENCES gaussian_drafts(id),
    idempotency_key uuid NOT NULL UNIQUE,
    confirmation jsonb NOT NULL,
    calculation bytea NOT NULL,
    calculation_sha256 text NOT NULL,
    state text NOT NULL DEFAULT 'queued',
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Bind every accepted submission key, including keys from a second confirmation tab.
CREATE TABLE IF NOT EXISTS gaussian_submissions (
    idempotency_key uuid PRIMARY KEY,
    job_id uuid NOT NULL REFERENCES gaussian_jobs(id)
);
INSERT INTO gaussian_submissions(idempotency_key,job_id)
SELECT idempotency_key,id FROM gaussian_jobs ON CONFLICT DO NOTHING;

ALTER TABLE gaussian_jobs ADD COLUMN IF NOT EXISTS run_id uuid;
ALTER TABLE gaussian_jobs ADD COLUMN IF NOT EXISTS execution_owner text;
ALTER TABLE gaussian_jobs ADD COLUMN IF NOT EXISTS started_at timestamptz;
ALTER TABLE gaussian_jobs ADD COLUMN IF NOT EXISTS finished_at timestamptz;
ALTER TABLE gaussian_jobs ADD COLUMN IF NOT EXISTS outcome jsonb;
CREATE UNIQUE INDEX IF NOT EXISTS gaussian_single_active ON gaussian_jobs ((true))
    WHERE state IN ('running','cancelling');
DROP INDEX IF EXISTS gaussian_single_running;
CREATE INDEX IF NOT EXISTS gaussian_fifo ON gaussian_jobs(created_at,id) WHERE state='queued';

CREATE TABLE IF NOT EXISTS gaussian_scan_points (
    job_id uuid NOT NULL REFERENCES gaussian_jobs(id),
    point_index int NOT NULL CHECK (point_index >= 0),
    target double precision NOT NULL,
    actual double precision NOT NULL,
    energy_eh double precision NOT NULL,
    atoms jsonb NOT NULL,
    PRIMARY KEY (job_id, point_index)
);
