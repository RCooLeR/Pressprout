CREATE TABLE routes (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
normalized_path VARBINARY(512) NOT NULL,
content_id BINARY(16) NOT NULL,
kind VARCHAR(16) NOT NULL CHECK (kind IN ('canonical','redirect')),
PRIMARY KEY (site_id, host_id, normalized_path),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

