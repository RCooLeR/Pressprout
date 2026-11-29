CREATE TABLE analytics_settings (
    site_id BINARY(16) PRIMARY KEY,
    enabled BOOLEAN NOT NULL,
    settings_version BIGINT NOT NULL CHECK (settings_version > 0),
    updated_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
