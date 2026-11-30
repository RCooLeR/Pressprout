DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_packages WHERE revision<>1) THEN
        RAISE EXCEPTION 'retained download package edits require a verified pre-update backup';
    END IF;
    ALTER TABLE download_packages DROP COLUMN revision;
END $$;
