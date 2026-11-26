CREATE TABLE revision_gallery_images (
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL,
site_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
field_id BINARY(16) NOT NULL,
PRIMARY KEY (content_id,revision,version_id,field_id),
KEY revision_gallery_images_version_idx (site_id,version_id),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE,
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
