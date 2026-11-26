DO $$
BEGIN
    LOCK TABLE wordpress_event_feed_identities IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wordpress_event_feed_identities) THEN
        RAISE EXCEPTION 'retained WordPress Event feed data requires a verified pre-update backup';
    END IF;
    DROP TABLE wordpress_event_feed_identities;
END $$;
