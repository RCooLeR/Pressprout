DO $$
BEGIN
    LOCK TABLE site_sections IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_sections WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden site sections before downgrading';
    END IF;
    ALTER TABLE site_sections
        DROP CONSTRAINT site_sections_pkey,
        ADD CONSTRAINT site_sections_pkey PRIMARY KEY (site_id, section_key),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
