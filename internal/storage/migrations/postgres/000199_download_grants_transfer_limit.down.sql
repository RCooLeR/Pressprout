DO $$
BEGIN
    LOCK TABLE download_grants IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_grants WHERE download_limit<>0 OR downloads_used<>0) THEN
        RAISE EXCEPTION 'retained download transfer limits require a verified pre-update backup';
    END IF;
    ALTER TABLE download_grants DROP COLUMN download_limit, DROP COLUMN downloads_used;
END $$;
