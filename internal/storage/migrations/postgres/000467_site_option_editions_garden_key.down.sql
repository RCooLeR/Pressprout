DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM site_option_editions WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden site option editions before downgrading';
    END IF;
END $$;
ALTER TABLE site_option_editions
    DROP CONSTRAINT site_option_editions_pkey,
    ADD CONSTRAINT site_option_editions_pkey PRIMARY KEY (site_id, page_key, locale),
    ALTER COLUMN garden_id DROP NOT NULL;
