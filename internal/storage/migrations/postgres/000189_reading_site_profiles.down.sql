DO $$
BEGIN
    LOCK TABLE reading_site_profiles IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM reading_site_profiles) THEN
        RAISE EXCEPTION 'saved site profiles require a verified pre-update backup';
    END IF;
    DROP TABLE reading_site_profiles;
END $$;
