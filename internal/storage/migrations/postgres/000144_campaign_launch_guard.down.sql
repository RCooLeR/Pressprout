DO $$
BEGIN
    LOCK TABLE editorial_campaigns IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM editorial_campaigns) THEN
        RAISE EXCEPTION 'Retained editorial campaigns require a verified pre-update backup';
    END IF;
END
$$;
ALTER TABLE publication_schedules DROP COLUMN campaign_launch;
