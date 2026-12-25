ALTER TABLE content_type_archive_redirects
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT content_type_archive_redirects_pkey,
    ADD PRIMARY KEY (site_id, garden_id, slug);
