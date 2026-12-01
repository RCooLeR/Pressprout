CREATE TABLE documentation_import_editions (
site_id BINARY(16) NOT NULL,
software_release VARCHAR(32) NOT NULL,
topic_id VARCHAR(96) NOT NULL,
locale VARCHAR(35) NOT NULL,
content_id BINARY(16) NOT NULL,
docs_revision BIGINT NOT NULL CHECK (docs_revision>0),
facts_digest VARCHAR(64) NOT NULL,
source_document LONGTEXT,
override_paths LONGTEXT,
purged BOOLEAN NOT NULL DEFAULT FALSE,
PRIMARY KEY(site_id,software_release,topic_id,locale),
UNIQUE(site_id,content_id),
FOREIGN KEY(site_id,software_release) REFERENCES documentation_import_releases(site_id,software_release),
CHECK ((purged AND source_document IS NULL AND override_paths IS NULL) OR (NOT purged AND source_document IS NOT NULL AND override_paths IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
