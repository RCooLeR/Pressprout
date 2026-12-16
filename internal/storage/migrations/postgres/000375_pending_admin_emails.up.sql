CREATE TABLE pending_admin_emails (
    site_id UUID NOT NULL,
    address VARCHAR(254) NOT NULL,
    code_hash CHAR(64) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id)
);
