-- require_no_subgarden_type_archives
ALTER TABLE content_type_archives
    DROP INDEX content_type_archives_slug,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, type_id),
    ADD UNIQUE KEY content_type_archives_slug (site_id, slug),
    MODIFY COLUMN garden_id BINARY(16) NULL;
