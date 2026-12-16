DO $$
BEGIN
    LOCK TABLE download_package_files IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_package_files WHERE archived) THEN
        RAISE EXCEPTION 'restore archived download versions before downgrading';
    END IF;
    ALTER TABLE download_package_files DROP COLUMN archived;
END $$;
