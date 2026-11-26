CREATE TABLE schema_versions (
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version > 0),
definition JSONB NOT NULL,
PRIMARY KEY (type_id, schema_version),
FOREIGN KEY (type_id) REFERENCES content_types(type_id)
);

