CREATE TABLE content_promotion_links (
site_id BINARY(16) NOT NULL,
source_site_id BINARY(16) NOT NULL,
source_content_id BINARY(16) NOT NULL,
target_content_id BINARY(16) NOT NULL,
source_revision BIGINT NOT NULL CHECK (source_revision>0),
source_document LONGTEXT NOT NULL,
override_paths LONGTEXT NOT NULL,
detached BOOLEAN NOT NULL DEFAULT FALSE,
PRIMARY KEY (site_id,source_site_id,source_content_id),
UNIQUE (site_id,target_content_id),
FOREIGN KEY (target_content_id,site_id) REFERENCES content_items(content_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

