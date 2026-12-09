CREATE TABLE IF NOT EXISTS queue_controls (
    site_id BINARY(16) NOT NULL,
    queue VARCHAR(64) NOT NULL,
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, queue)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
