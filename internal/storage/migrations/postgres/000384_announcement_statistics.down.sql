DO $$
BEGIN
    LOCK TABLE announcement_statistics IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM announcement_statistics) THEN
        RAISE EXCEPTION 'remove announcements with statistics before downgrading';
    END IF;
    DROP TABLE announcement_statistics;
END $$;
