DO $$
BEGIN
    LOCK TABLE taxonomy_localizations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_localizations WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden taxonomy localizations before downgrading';
    END IF;
    ALTER TABLE taxonomy_localizations
        DROP CONSTRAINT taxonomy_localizations_garden_slug_key,
        ADD CONSTRAINT taxonomy_localizations_site_id_locale_kind_normalized_slug_key UNIQUE (site_id, locale, kind, normalized_slug),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
