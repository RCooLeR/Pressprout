CREATE TABLE public_forms (
site_id UUID NOT NULL,
form_key VARCHAR(63) COLLATE "C" NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL,
definition JSONB NOT NULL,
window_minute BIGINT NOT NULL,
window_count INTEGER NOT NULL CHECK (window_count >= 0),
PRIMARY KEY (site_id, form_key),
FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id),
FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version)
);
