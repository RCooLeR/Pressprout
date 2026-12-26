DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM site_sections WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden site sections before downgrading';
    END IF;
END $$;
ALTER TABLE site_sections
    DROP CONSTRAINT site_sections_pkey,
    ADD CONSTRAINT site_sections_pkey PRIMARY KEY (site_id, section_key),
    ALTER COLUMN garden_id DROP NOT NULL;
