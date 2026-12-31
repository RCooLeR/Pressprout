CREATE TABLE site_totp_policy (
    site_id BINARY(16) NOT NULL,
    required_roles TEXT NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
