CREATE TABLE type_schema_updates (
type_id BINARY(16) PRIMARY KEY,
base_version BIGINT NOT NULL,
target_version BIGINT NOT NULL,
phase VARCHAR(16) NOT NULL CHECK (phase IN ('build','cleanup')),
cursor_content_id BINARY(16),
CHECK (target_version = base_version + 1),
FOREIGN KEY (type_id, base_version) REFERENCES schema_versions(type_id, schema_version),
FOREIGN KEY (type_id, target_version) REFERENCES schema_versions(type_id, schema_version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
