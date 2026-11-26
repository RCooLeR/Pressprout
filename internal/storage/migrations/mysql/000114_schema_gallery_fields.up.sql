CREATE TABLE schema_gallery_fields (
type_id BINARY(16) NOT NULL,
schema_version BIGINT NOT NULL,
field_id BINARY(16) NOT NULL,
PRIMARY KEY (type_id,schema_version,field_id),
FOREIGN KEY (type_id,schema_version) REFERENCES schema_versions(type_id,schema_version) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
