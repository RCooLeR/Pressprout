ALTER TABLE feed_changes
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, garden_id, locale, type_id);
