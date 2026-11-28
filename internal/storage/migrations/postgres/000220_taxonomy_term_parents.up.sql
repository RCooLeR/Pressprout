ALTER TABLE taxonomy_terms ADD COLUMN parent_id UUID,
    ADD CONSTRAINT taxonomy_term_parent_fk FOREIGN KEY (site_id,parent_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind);
CREATE INDEX taxonomy_term_parent_idx ON taxonomy_terms(site_id,parent_id,kind) WHERE parent_id IS NOT NULL;
