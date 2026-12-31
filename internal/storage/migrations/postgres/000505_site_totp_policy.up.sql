CREATE TABLE site_totp_policy (
    site_id UUID NOT NULL,
    required_roles TEXT NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id)
);
