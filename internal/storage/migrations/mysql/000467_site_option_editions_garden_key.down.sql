-- require_no_subgarden_site_option_editions
ALTER TABLE site_option_editions
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, page_key, locale),
    MODIFY COLUMN garden_id BINARY(16) NULL;
