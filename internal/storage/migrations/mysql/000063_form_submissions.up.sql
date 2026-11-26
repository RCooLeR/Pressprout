CREATE TABLE form_submissions (
site_id BINARY(16) NOT NULL,
form_key VARBINARY(63) NOT NULL,
submission_id BINARY(16) NOT NULL,
form_version BIGINT NOT NULL CHECK (form_version > 0),
type_id BINARY(16) NOT NULL,
schema_version BIGINT NOT NULL,
fields JSON NOT NULL,
fingerprint VARBINARY(64) NOT NULL,
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, form_key, submission_id),
FOREIGN KEY (site_id, form_key) REFERENCES public_forms(site_id, form_key),
FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version)
);
