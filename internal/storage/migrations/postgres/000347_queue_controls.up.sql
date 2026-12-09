CREATE TABLE IF NOT EXISTS queue_controls (
    site_id UUID NOT NULL,
    queue VARCHAR(64) NOT NULL,
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, queue)
);
