CREATE TABLE shared_field_editions (
edition_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
translation_group_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version>0),
fields JSON NOT NULL,
created_at DATETIME(6) NOT NULL,
FOREIGN KEY (translation_group_id,site_id,type_id) REFERENCES translation_groups(translation_group_id,site_id,type_id),
FOREIGN KEY (type_id,schema_version) REFERENCES schema_versions(type_id,schema_version),
KEY shared_edition_group (translation_group_id,site_id,type_id,created_at,edition_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
