DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_packages WHERE terms_version<>0 OR terms_required) THEN
        RAISE EXCEPTION 'retained download terms require a verified pre-update backup';
    END IF;
    ALTER TABLE download_packages DROP COLUMN terms_version, DROP COLUMN terms_required;
END $$;
