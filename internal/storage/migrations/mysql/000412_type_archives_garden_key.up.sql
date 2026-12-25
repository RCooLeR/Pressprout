ALTER TABLE content_type_archives
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, garden_id, type_id),
    DROP INDEX content_type_archives_slug,
    ADD UNIQUE KEY content_type_archives_slug (site_id, garden_id, slug);
