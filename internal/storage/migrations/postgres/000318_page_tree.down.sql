DO $$
BEGIN
    LOCK TABLE page_tree IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM page_tree) THEN
        RAISE EXCEPTION 'retained page tree positions require a verified pre-update backup';
    END IF;
    DROP TABLE page_tree;
END $$;
