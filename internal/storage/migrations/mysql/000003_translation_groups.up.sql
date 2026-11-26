CREATE TABLE translation_groups (
translation_group_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
UNIQUE (translation_group_id, site_id, type_id),
FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

