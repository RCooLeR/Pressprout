DO $$
BEGIN
    LOCK TABLE content_type_archives IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM content_type_archives WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove per-garden archive settings before downgrading';
    END IF;
    ALTER TABLE content_type_archives
        DROP CONSTRAINT content_type_archives_site_garden_slug_key,
        DROP CONSTRAINT content_type_archives_pkey,
        ADD PRIMARY KEY (site_id, type_id),
        ADD CONSTRAINT content_type_archives_site_id_slug_key UNIQUE (site_id, slug),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
