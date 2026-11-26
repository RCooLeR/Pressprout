CREATE TABLE site_seo_settings (
site_id BINARY(16) PRIMARY KEY,
version BIGINT NOT NULL CHECK (version > 0),
definition JSON NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
