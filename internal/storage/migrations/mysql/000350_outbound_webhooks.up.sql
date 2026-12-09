CREATE TABLE IF NOT EXISTS outbound_webhooks (
    site_id BINARY(16) NOT NULL,
    webhook_id BINARY(16) NOT NULL,
    name VARCHAR(120) NOT NULL,
    target_url VARCHAR(512) NOT NULL,
    events_json TEXT NOT NULL,
    secret_hmac VARCHAR(128) NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, webhook_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
