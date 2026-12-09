CREATE TABLE IF NOT EXISTS background_jobs (
    site_id UUID NOT NULL,
    job_id UUID NOT NULL,
    queue VARCHAR(64) NOT NULL,
    job_type VARCHAR(128) NOT NULL,
    module_owner VARCHAR(64) NOT NULL DEFAULT '',
    state VARCHAR(24) NOT NULL,
    priority SMALLINT NOT NULL DEFAULT 0,
    unique_key VARCHAR(128) NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL,
    payload_summary VARCHAR(512) NOT NULL DEFAULT '',
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    timeout_seconds INT NOT NULL DEFAULT 60,
    available_at TIMESTAMPTZ NOT NULL,
    lease_owner UUID,
    lease_token UUID,
    lease_expires_at TIMESTAMPTZ,
    trace_id UUID,
    last_error_code VARCHAR(64) NOT NULL DEFAULT '',
    last_error_detail VARCHAR(512) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    PRIMARY KEY (site_id, job_id)
);
CREATE INDEX IF NOT EXISTS background_jobs_claim_idx ON background_jobs (site_id, queue, state, available_at, priority DESC, created_at);
CREATE INDEX IF NOT EXISTS background_jobs_list_idx ON background_jobs (site_id, state, created_at DESC);
CREATE INDEX IF NOT EXISTS background_jobs_unique_idx ON background_jobs (site_id, queue, job_type, unique_key, state);
