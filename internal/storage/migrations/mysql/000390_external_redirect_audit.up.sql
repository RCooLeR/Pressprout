CREATE TABLE external_redirect_audit (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    source_path VARBINARY(512) NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    action VARCHAR(16) NOT NULL CHECK (action IN ('set', 'remove')),
    target_url VARCHAR(2048) NOT NULL,
    status INT NOT NULL CHECK (status IN (301, 302, 307, 308)),
    actor_id BINARY(16),
    occurred_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, host_id, source_path, version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
