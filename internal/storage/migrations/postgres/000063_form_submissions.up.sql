CREATE TABLE form_submissions (
site_id UUID NOT NULL,
form_key VARCHAR(63) COLLATE "C" NOT NULL,
submission_id UUID NOT NULL,
form_version BIGINT NOT NULL CHECK (form_version > 0),
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL,
fields JSONB NOT NULL,
fingerprint CHAR(64) COLLATE "C" NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, form_key, submission_id),
FOREIGN KEY (site_id, form_key) REFERENCES public_forms(site_id, form_key),
FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version)
);
