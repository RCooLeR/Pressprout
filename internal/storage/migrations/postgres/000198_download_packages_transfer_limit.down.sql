DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_packages WHERE download_limit<>0) THEN
        RAISE EXCEPTION 'retained download transfer limits require a verified pre-update backup';
    END IF;
    ALTER TABLE download_packages DROP COLUMN download_limit;
END $$;
