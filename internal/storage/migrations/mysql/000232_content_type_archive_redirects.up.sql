CREATE TABLE content_type_archive_redirects (
site_id BINARY(16) NOT NULL,
slug VARCHAR(200) NOT NULL,
type_id BINARY(16) NOT NULL,
PRIMARY KEY (site_id,slug),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
