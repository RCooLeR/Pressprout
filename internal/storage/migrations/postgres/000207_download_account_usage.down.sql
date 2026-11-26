DO $$
BEGIN
    LOCK TABLE download_account_usage IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_account_usage) THEN
        RAISE EXCEPTION 'retained account download quota data requires a verified pre-update backup';
    END IF;
    DROP TABLE download_account_usage;
END $$;
