SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
CREATE TABLE documentation_import_releases (
site_id UUID NOT NULL,
software_release VARCHAR(32) COLLATE "C" NOT NULL,
type_id UUID NOT NULL,
docs_revision BIGINT NOT NULL CHECK (docs_revision>0),
bundle_digest VARCHAR(64) COLLATE "C" NOT NULL,
source_commit VARCHAR(40) COLLATE "C" NOT NULL,
generation BIGINT NOT NULL CHECK (generation>0),
PRIMARY KEY(site_id,software_release),
FOREIGN KEY(type_id,site_id) REFERENCES content_types(type_id,site_id)
);
