DO $$
BEGIN
    LOCK TABLE taxonomy_slug_claims IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_slug_claims WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden taxonomy slug claims before downgrading';
    END IF;
    ALTER TABLE taxonomy_slug_claims
        DROP CONSTRAINT taxonomy_slug_claims_pkey,
        ADD CONSTRAINT taxonomy_slug_claims_pkey PRIMARY KEY (site_id, locale, kind, normalized_slug),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
