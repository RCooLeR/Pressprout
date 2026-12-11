CREATE TABLE IF NOT EXISTS analytics_provider_connections (
    site_id BINARY(16) NOT NULL,
    provider VARCHAR(64) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    config_json MEDIUMTEXT NOT NULL,
    secrets_enc LONGBLOB,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, provider)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
