ALTER TABLE taxonomy_terms
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD INDEX taxonomy_terms_garden_idx (site_id, garden_id, kind, term_id);
