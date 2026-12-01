CREATE TABLE documentation_import_releases (
site_id BINARY(16) NOT NULL,
software_release VARCHAR(32) NOT NULL,
type_id BINARY(16) NOT NULL,
docs_revision BIGINT NOT NULL CHECK (docs_revision>0),
bundle_digest VARCHAR(64) NOT NULL,
source_commit VARCHAR(40) NOT NULL,
generation BIGINT NOT NULL CHECK (generation>0),
PRIMARY KEY(site_id,software_release),
FOREIGN KEY(type_id,site_id) REFERENCES content_types(type_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
