CREATE TABLE IF NOT EXISTS scheduled_tasks (
    site_id UUID NOT NULL,
    task_key VARCHAR(128) NOT NULL,
    module_owner VARCHAR(64) NOT NULL DEFAULT '',
    job_type VARCHAR(128) NOT NULL,
    queue VARCHAR(64) NOT NULL DEFAULT 'default',
    interval_seconds INT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    next_run_at TIMESTAMPTZ NOT NULL,
    last_run_at TIMESTAMPTZ,
    last_job_id UUID,
    last_outcome VARCHAR(32) NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, task_key)
);
