CREATE TABLE content_type_archives (
site_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
enabled BOOLEAN NOT NULL,
slug VARCHAR(200),
PRIMARY KEY (site_id,type_id),
UNIQUE KEY content_type_archives_slug (site_id,slug),
CHECK (enabled OR slug IS NULL),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
