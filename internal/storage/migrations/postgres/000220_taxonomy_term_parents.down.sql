DO $$
BEGIN
    LOCK TABLE taxonomy_terms IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_terms WHERE parent_id IS NOT NULL) THEN
        RAISE EXCEPTION 'retained category hierarchy requires a verified pre-update backup';
    END IF;
    DROP INDEX taxonomy_term_parent_idx;
    ALTER TABLE taxonomy_terms DROP CONSTRAINT taxonomy_term_parent_fk, DROP COLUMN parent_id;
END $$;
