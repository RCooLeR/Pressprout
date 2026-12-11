CREATE TABLE IF NOT EXISTS analytics_provider_connections (
    site_id UUID NOT NULL,
    provider VARCHAR(64) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    config_json TEXT NOT NULL,
    secrets_enc BYTEA,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, provider)
);
