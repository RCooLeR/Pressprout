DO $$
BEGIN
    LOCK TABLE taxonomy_terms IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_terms WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden taxonomy terms before downgrading';
    END IF;
    DROP INDEX taxonomy_terms_garden_idx;
    ALTER TABLE taxonomy_terms ALTER COLUMN garden_id DROP NOT NULL;
END $$;
