CREATE TABLE content_syndication_keys (
site_id BINARY(16) PRIMARY KEY,
key_id VARCHAR(64) NOT NULL,
public_key VARCHAR(64) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

