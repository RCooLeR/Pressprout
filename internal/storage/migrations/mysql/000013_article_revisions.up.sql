CREATE TABLE article_revisions (
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
type_id BINARY(16) NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version>0),
title VARCHAR(1024) NOT NULL,
slug VARCHAR(512) NOT NULL,
body LONGTEXT NOT NULL,
fields JSON NOT NULL,
editor_id BINARY(16) NOT NULL,
created_at DATETIME(6) NOT NULL,
PRIMARY KEY(content_id,revision),
FOREIGN KEY(content_id,type_id) REFERENCES content_items(content_id,type_id),
FOREIGN KEY(type_id,schema_version) REFERENCES schema_versions(type_id,schema_version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
