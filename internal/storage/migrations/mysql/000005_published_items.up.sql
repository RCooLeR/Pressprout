CREATE TABLE published_items (
content_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
title VARCHAR(1024) NOT NULL,
host_id BINARY(16) NOT NULL,
canonical_path VARBINARY(512) NOT NULL,
visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('public','private')),
published_at DATETIME(6) NOT NULL,
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
FOREIGN KEY (content_id, site_id, type_id, locale) REFERENCES content_items(content_id, site_id, type_id, locale)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

