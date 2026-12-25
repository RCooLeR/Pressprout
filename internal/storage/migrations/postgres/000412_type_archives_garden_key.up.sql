ALTER TABLE content_type_archives
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT content_type_archives_pkey,
    ADD PRIMARY KEY (site_id, garden_id, type_id),
    DROP CONSTRAINT content_type_archives_site_id_slug_key,
    ADD CONSTRAINT content_type_archives_site_garden_slug_key UNIQUE (site_id, garden_id, slug);
