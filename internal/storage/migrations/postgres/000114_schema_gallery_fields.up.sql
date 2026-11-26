CREATE TABLE schema_gallery_fields (
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL,
field_id UUID NOT NULL,
PRIMARY KEY (type_id,schema_version,field_id),
FOREIGN KEY (type_id,schema_version) REFERENCES schema_versions(type_id,schema_version) ON DELETE CASCADE
);
