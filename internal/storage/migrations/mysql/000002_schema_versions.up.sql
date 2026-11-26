CREATE TABLE schema_versions (
type_id BINARY(16) NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version > 0),
definition JSON NOT NULL,
PRIMARY KEY (type_id, schema_version),
FOREIGN KEY (type_id) REFERENCES content_types(type_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

