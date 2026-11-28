-- require_no_taxonomy_parents
ALTER TABLE taxonomy_terms DROP FOREIGN KEY taxonomy_term_parent_fk, DROP INDEX taxonomy_term_parent_idx, DROP COLUMN parent_id;
