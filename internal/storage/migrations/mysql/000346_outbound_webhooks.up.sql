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

CREATE TABLE IF NOT EXISTS outbound_webhook_deliveries (
    site_id BINARY(16) NOT NULL,
    delivery_id BINARY(16) NOT NULL,
    webhook_id BINARY(16) NOT NULL,
    event_name VARCHAR(64) NOT NULL,
    job_id BINARY(16),
    status_code INT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    outcome VARCHAR(24) NOT NULL,
    error_detail VARCHAR(512) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, delivery_id),
    INDEX outbound_webhook_deliveries_idx (site_id, webhook_id, created_at),
    CONSTRAINT fk_outbound_webhook_deliveries FOREIGN KEY (site_id, webhook_id) REFERENCES outbound_webhooks(site_id, webhook_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
