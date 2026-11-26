CREATE TABLE audit_entries (
audit_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
actor_id BINARY(16) NOT NULL,
action VARCHAR(64) NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
created_at DATETIME(6) NOT NULL,
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

