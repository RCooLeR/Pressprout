CREATE TABLE external_redirects (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    source_path VARBINARY(512) NOT NULL,
    is_prefix TINYINT(1) NOT NULL,
    target_url VARCHAR(2048) NOT NULL,
    status INT NOT NULL CHECK (status IN (301, 302, 307, 308)),
    version BIGINT NOT NULL CHECK (version > 0),
    active TINYINT(1) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    updated_by BINARY(16),
    PRIMARY KEY (site_id, host_id, source_path)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
