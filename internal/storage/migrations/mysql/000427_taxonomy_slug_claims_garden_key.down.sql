-- require_no_subgarden_taxonomy_slug_claims
ALTER TABLE taxonomy_slug_claims
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, locale, kind, normalized_slug),
    MODIFY COLUMN garden_id BINARY(16) NULL;
