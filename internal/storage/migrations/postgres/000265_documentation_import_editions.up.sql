SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
CREATE TABLE documentation_import_editions (
site_id UUID NOT NULL,
software_release VARCHAR(32) COLLATE "C" NOT NULL,
topic_id VARCHAR(96) COLLATE "C" NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
content_id UUID NOT NULL,
docs_revision BIGINT NOT NULL CHECK (docs_revision>0),
facts_digest VARCHAR(64) COLLATE "C" NOT NULL,
source_document TEXT,
override_paths TEXT,
purged BOOLEAN NOT NULL DEFAULT FALSE,
PRIMARY KEY(site_id,software_release,topic_id,locale),
UNIQUE(site_id,content_id),
FOREIGN KEY(site_id,software_release) REFERENCES documentation_import_releases(site_id,software_release),
CHECK ((purged AND source_document IS NULL AND override_paths IS NULL) OR (NOT purged AND source_document IS NOT NULL AND override_paths IS NOT NULL))
);
