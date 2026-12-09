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
