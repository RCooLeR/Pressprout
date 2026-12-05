DO $$
BEGIN
    LOCK TABLE site_sections IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_sections) THEN
        RAISE EXCEPTION 'retained site sections require a verified pre-update backup';
    END IF;
    DROP TABLE site_sections;
END $$;
