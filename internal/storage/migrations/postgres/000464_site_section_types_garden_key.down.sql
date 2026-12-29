DO $$
BEGIN
    LOCK TABLE site_section_types IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_section_types WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden site section types before downgrading';
    END IF;
    DROP INDEX site_section_types_section_idx;
    ALTER TABLE site_section_types
        DROP CONSTRAINT site_section_types_garden_section_fkey,
        DROP CONSTRAINT site_section_types_pkey,
        ADD CONSTRAINT site_section_types_pkey PRIMARY KEY (site_id, type_id),
        ALTER COLUMN garden_id DROP NOT NULL;
    CREATE INDEX site_section_types_section_idx ON site_section_types(site_id, section_key);
END $$;
