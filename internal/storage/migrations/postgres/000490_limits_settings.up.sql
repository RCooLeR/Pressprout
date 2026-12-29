CREATE TABLE site_limits_settings (
    site_id UUID NOT NULL,
    limits JSONB NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id)
);
