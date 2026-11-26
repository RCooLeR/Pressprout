DO $$
BEGIN
    LOCK TABLE wordpress_feed_imports IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wordpress_feed_imports) THEN
        RAISE EXCEPTION 'retained WordPress feed bindings require a verified pre-update backup';
    END IF;
    DROP TABLE wordpress_feed_imports;
END $$;
