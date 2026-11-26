CREATE TABLE revision_gallery_images (
content_id UUID NOT NULL,
revision BIGINT NOT NULL,
site_id UUID NOT NULL,
version_id UUID NOT NULL,
field_id UUID NOT NULL,
PRIMARY KEY (content_id,revision,version_id,field_id),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE,
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id)
);
CREATE INDEX revision_gallery_images_version_idx ON revision_gallery_images (site_id,version_id);
