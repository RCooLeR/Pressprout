ALTER TABLE site_option_editions
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT site_option_editions_pkey,
    ADD CONSTRAINT site_option_editions_pkey PRIMARY KEY (site_id, page_key, garden_id, locale);
