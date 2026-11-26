DO $$
BEGIN
    LOCK TABLE download_package_passwords IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_package_passwords) THEN
        RAISE EXCEPTION 'retained download package password policies require a verified pre-update backup';
    END IF;
    DROP TABLE download_package_passwords;
END $$;
