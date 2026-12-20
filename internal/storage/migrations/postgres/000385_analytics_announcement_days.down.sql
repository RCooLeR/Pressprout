DO $$
BEGIN
    LOCK TABLE analytics_announcement_days IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM analytics_announcement_days) THEN
        RAISE EXCEPTION 'remove announcements with daily statistics before downgrading';
    END IF;
    DROP TABLE analytics_announcement_days;
END $$;
