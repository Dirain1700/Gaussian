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
