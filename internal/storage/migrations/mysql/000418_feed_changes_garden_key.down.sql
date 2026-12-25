-- require_no_subgarden_feed_changes
ALTER TABLE feed_changes
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, locale, type_id),
    MODIFY COLUMN garden_id BINARY(16) NULL;
