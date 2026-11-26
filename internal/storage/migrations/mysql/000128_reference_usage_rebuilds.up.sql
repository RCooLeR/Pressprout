CREATE TABLE reference_usage_rebuilds (
site_id BINARY(16) PRIMARY KEY,
after_content_id BINARY(16),
after_revision BIGINT NOT NULL DEFAULT 0 CHECK (after_revision>=0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
