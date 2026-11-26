CREATE TABLE shared_field_editions (
edition_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
translation_group_id UUID NOT NULL,
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version>0),
fields JSONB NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
FOREIGN KEY (translation_group_id,site_id,type_id) REFERENCES translation_groups(translation_group_id,site_id,type_id),
FOREIGN KEY (type_id,schema_version) REFERENCES schema_versions(type_id,schema_version)
);
CREATE INDEX shared_edition_group ON shared_field_editions(translation_group_id,site_id,type_id,created_at,edition_id);
