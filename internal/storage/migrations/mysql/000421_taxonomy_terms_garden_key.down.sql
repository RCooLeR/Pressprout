-- require_no_subgarden_taxonomy_terms
ALTER TABLE taxonomy_terms
    DROP INDEX taxonomy_terms_garden_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
