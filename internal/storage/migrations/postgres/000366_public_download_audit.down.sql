DO $$
BEGIN
    LOCK TABLE download_audit IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_audit WHERE public_version_id IS NOT NULL) THEN
        RAISE EXCEPTION 'retained public download history requires a verified pre-update backup';
    END IF;
    ALTER TABLE download_audit DROP COLUMN public_version_id;
END $$;
