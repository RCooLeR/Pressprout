CREATE TABLE IF NOT EXISTS worker_heartbeats (
    site_id UUID NOT NULL,
    worker_id UUID NOT NULL,
    hostname VARCHAR(128) NOT NULL DEFAULT '',
    queues_json TEXT NOT NULL,
    active_jobs INT NOT NULL DEFAULT 0,
    max_concurrency INT NOT NULL DEFAULT 1,
    started_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    build_version VARCHAR(64) NOT NULL DEFAULT '',
    PRIMARY KEY (site_id, worker_id)
);
