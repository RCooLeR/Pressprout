DO $$
BEGIN
    LOCK TABLE feed_changes IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM feed_changes WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove per-garden feed checkpoints before downgrading';
    END IF;
    ALTER TABLE feed_changes
        DROP CONSTRAINT feed_changes_pkey,
        ADD PRIMARY KEY (site_id, locale, type_id),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
