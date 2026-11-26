DO $$
BEGIN
    LOCK TABLE wordpress_feed_imports, published_items IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wordpress_feed_imports) THEN
        RAISE EXCEPTION 'retained WordPress feed identities require a verified pre-update backup';
    END IF;
    UPDATE published_items SET wordpress_feed_member=TRUE WHERE NOT wordpress_feed_member;
END $$;
