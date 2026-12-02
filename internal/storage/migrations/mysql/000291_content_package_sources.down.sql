-- require_no_repository_content_links
ALTER TABLE content_promotion_links DROP CHECK content_promotion_source_kind, DROP PRIMARY KEY, DROP COLUMN source_kind, ADD PRIMARY KEY(site_id,source_site_id,source_content_id);
