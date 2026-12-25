ALTER TABLE feed_changes
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT feed_changes_pkey,
    ADD PRIMARY KEY (site_id, garden_id, locale, type_id);
