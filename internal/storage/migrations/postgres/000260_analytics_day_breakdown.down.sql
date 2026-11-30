DO $$
BEGIN
    LOCK TABLE analytics_days IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM analytics_days WHERE listing_views<>0 OR search_views<>0 OR social_views<>0) THEN
        RAISE EXCEPTION 'retained analytics listing and referrer category statistics require a verified pre-update backup';
    END IF;
    ALTER TABLE analytics_days DROP COLUMN listing_views, DROP COLUMN search_views, DROP COLUMN social_views;
END $$;
