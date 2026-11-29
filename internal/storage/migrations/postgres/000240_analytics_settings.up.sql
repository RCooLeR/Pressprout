CREATE TABLE analytics_settings (
    site_id UUID PRIMARY KEY,
    enabled BOOLEAN NOT NULL,
    settings_version BIGINT NOT NULL CHECK (settings_version > 0),
    updated_at TIMESTAMPTZ(6) NOT NULL
);
