DO $$
BEGIN
    LOCK TABLE analytics_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM analytics_settings WHERE NOT not_found_monitor) THEN
        RAISE EXCEPTION 'a retained 404 monitor setting requires a verified pre-update backup';
    END IF;
    ALTER TABLE analytics_settings DROP COLUMN not_found_monitor;
END $$;
