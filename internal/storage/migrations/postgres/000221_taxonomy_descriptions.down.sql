DO $$
BEGIN
    LOCK TABLE taxonomy_localizations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_localizations WHERE description<>'') THEN
        RAISE EXCEPTION 'retained term descriptions require a verified pre-update backup';
    END IF;
    ALTER TABLE taxonomy_localizations DROP COLUMN description;
END $$;
