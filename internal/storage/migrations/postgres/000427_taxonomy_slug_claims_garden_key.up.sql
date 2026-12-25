ALTER TABLE taxonomy_slug_claims
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT taxonomy_slug_claims_pkey,
    ADD CONSTRAINT taxonomy_slug_claims_pkey PRIMARY KEY (site_id, garden_id, locale, kind, normalized_slug);
