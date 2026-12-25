-- require_no_subgarden_archive_redirects
ALTER TABLE content_type_archive_redirects
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, slug),
    MODIFY COLUMN garden_id BINARY(16) NULL;
