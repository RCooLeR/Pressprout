CREATE TABLE content_quality_pending (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
saved_revision BIGINT NOT NULL CHECK (saved_revision > 0),
saved_version BIGINT NOT NULL CHECK (saved_version > 0),
available_at DATETIME(6) NOT NULL,
attempts INTEGER NOT NULL CHECK (attempts BETWEEN 0 AND 16),
lease_token BINARY(16),
lease_actor BINARY(16),
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
CHECK ((lease_token IS NULL) = (lease_actor IS NULL)),
INDEX content_quality_pending_ready(site_id,available_at,content_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
