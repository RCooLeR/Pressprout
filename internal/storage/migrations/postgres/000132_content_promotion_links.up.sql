CREATE TABLE content_promotion_links (
site_id UUID NOT NULL,
source_site_id UUID NOT NULL,
source_content_id UUID NOT NULL,
target_content_id UUID NOT NULL,
source_revision BIGINT NOT NULL CHECK (source_revision>0),
source_document TEXT NOT NULL,
override_paths TEXT NOT NULL,
detached BOOLEAN NOT NULL DEFAULT FALSE,
PRIMARY KEY (site_id,source_site_id,source_content_id),
UNIQUE (site_id,target_content_id),
FOREIGN KEY (target_content_id,site_id) REFERENCES content_items(content_id,site_id)
);

