CREATE TABLE pending_admin_emails (
    site_id BINARY(16) NOT NULL,
    address VARCHAR(254) NOT NULL,
    code_hash CHAR(64) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id)
) ENGINE=InnoDB;
