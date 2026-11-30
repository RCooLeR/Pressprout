DO $$
BEGIN
    LOCK TABLE analytics_listing_days IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM analytics_listing_days) THEN
        RAISE EXCEPTION 'retained analytics listing statistics require a verified pre-update backup';
    END IF;
    DROP TABLE analytics_listing_days;
END $$;
