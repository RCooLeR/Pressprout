ALTER TABLE site_option_editions
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, page_key, garden_id, locale);
