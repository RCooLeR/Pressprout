ALTER TABLE content_purges
 ADD COLUMN source_kind VARCHAR(16) COLLATE "C",
 ADD COLUMN source_id UUID,
 ADD COLUMN source_content_id UUID,
 ADD COLUMN source_revision BIGINT,
 ADD CONSTRAINT content_purge_repository_source CHECK(
 (source_kind IS NULL AND source_id IS NULL AND source_content_id IS NULL AND source_revision IS NULL)
 OR (source_kind IS NOT NULL AND source_kind='repository' AND source_id IS NOT NULL AND source_id<>'00000000-0000-0000-0000-000000000000' AND source_content_id IS NOT NULL AND source_content_id<>'00000000-0000-0000-0000-000000000000' AND source_revision IS NOT NULL AND source_revision>0)),
 ADD CONSTRAINT content_purge_repository_identity UNIQUE(site_id,source_kind,source_id,source_content_id);
