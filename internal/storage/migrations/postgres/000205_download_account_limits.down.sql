DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_packages WHERE account_download_limit<>0) THEN
        RAISE EXCEPTION 'retained account download quota data requires a verified pre-update backup';
    END IF;
    ALTER TABLE download_packages DROP COLUMN account_download_limit;
END $$;
