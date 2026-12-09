CREATE TABLE IF NOT EXISTS outbound_webhooks (
    site_id UUID NOT NULL,
    webhook_id UUID NOT NULL,
    name VARCHAR(120) NOT NULL,
    target_url VARCHAR(512) NOT NULL,
    events_json TEXT NOT NULL,
    secret_hmac VARCHAR(128) NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, webhook_id)
);

CREATE TABLE IF NOT EXISTS outbound_webhook_deliveries (
    site_id UUID NOT NULL,
    delivery_id UUID NOT NULL,
    webhook_id UUID NOT NULL,
    event_name VARCHAR(64) NOT NULL,
    job_id UUID,
    status_code INT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    outcome VARCHAR(24) NOT NULL,
    error_detail VARCHAR(512) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, delivery_id),
    FOREIGN KEY (site_id, webhook_id) REFERENCES outbound_webhooks(site_id, webhook_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS outbound_webhook_deliveries_idx ON outbound_webhook_deliveries (site_id, webhook_id, created_at DESC);
