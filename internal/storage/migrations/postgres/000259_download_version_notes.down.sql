DO $$
BEGIN
    LOCK TABLE download_package_files IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_package_files WHERE notes<>'' OR notes_revision<>0) THEN
        RAISE EXCEPTION 'retained download version notes require a verified pre-update backup';
    END IF;
    ALTER TABLE download_package_files DROP COLUMN notes, DROP COLUMN notes_revision;
END $$;
