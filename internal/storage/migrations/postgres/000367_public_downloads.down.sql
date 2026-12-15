DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_packages WHERE public_version_id IS NOT NULL) THEN
        RAISE EXCEPTION 'withdraw public download links before downgrading';
    END IF;
    ALTER TABLE download_packages DROP COLUMN public_version_id;
END $$;
