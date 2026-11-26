DO $$
BEGIN
    LOCK TABLE download_package_terms IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_package_terms) THEN
        RAISE EXCEPTION 'retained download terms require a verified pre-update backup';
    END IF;
    DROP TABLE download_package_terms;
END $$;
