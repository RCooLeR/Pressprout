CREATE TABLE translation_groups (
translation_group_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
type_id UUID NOT NULL,
UNIQUE (translation_group_id, site_id, type_id),
FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
);

