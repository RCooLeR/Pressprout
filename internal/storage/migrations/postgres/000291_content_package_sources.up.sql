-- The historical source_site_id column stores the typed namespace UUID.
ALTER TABLE content_promotion_links
 ADD COLUMN source_kind VARCHAR(16) COLLATE "C" NOT NULL DEFAULT 'site',
 ADD CONSTRAINT content_promotion_source_kind CHECK(source_kind IN ('site','repository')),
 DROP CONSTRAINT content_promotion_links_pkey,
 ADD PRIMARY KEY(site_id,source_kind,source_site_id,source_content_id);
