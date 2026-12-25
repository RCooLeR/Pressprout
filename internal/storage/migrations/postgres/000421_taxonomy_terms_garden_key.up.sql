ALTER TABLE taxonomy_terms ALTER COLUMN garden_id SET NOT NULL;
CREATE INDEX taxonomy_terms_garden_idx ON taxonomy_terms (site_id, garden_id, kind, term_id);
