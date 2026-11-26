CREATE TABLE wordpress_import_items (
site_id UUID NOT NULL,
source_key VARCHAR(128) COLLATE "C" NOT NULL,
external_id BIGINT NOT NULL CHECK (external_id > 0),
group_key VARCHAR(128) COLLATE "C" NOT NULL,
content_id UUID NOT NULL UNIQUE,
fingerprint BYTEA NOT NULL CHECK (octet_length(fingerprint) = 32),
draft_revision BIGINT NOT NULL CHECK (draft_revision > 0),
content_version BIGINT NOT NULL CHECK (content_version > 0),
PRIMARY KEY (site_id, source_key, external_id),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);
