DO $$
BEGIN
    LOCK TABLE content_type_archive_redirects IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM content_type_archive_redirects WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove per-garden archive redirects before downgrading';
    END IF;
    ALTER TABLE content_type_archive_redirects
        DROP CONSTRAINT content_type_archive_redirects_pkey,
        ADD PRIMARY KEY (site_id, slug),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
