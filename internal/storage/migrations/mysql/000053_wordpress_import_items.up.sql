CREATE TABLE wordpress_import_items (
site_id BINARY(16) NOT NULL,
source_key VARBINARY(128) NOT NULL,
external_id BIGINT NOT NULL CHECK (external_id > 0),
group_key VARBINARY(128) NOT NULL,
content_id BINARY(16) NOT NULL UNIQUE,
fingerprint BINARY(32) NOT NULL,
draft_revision BIGINT NOT NULL CHECK (draft_revision > 0),
content_version BIGINT NOT NULL CHECK (content_version > 0),
PRIMARY KEY (site_id, source_key, external_id),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
