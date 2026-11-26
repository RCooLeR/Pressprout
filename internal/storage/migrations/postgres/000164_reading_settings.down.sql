DO $$
BEGIN
    LOCK TABLE reading_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM reading_settings) THEN
        RAISE EXCEPTION 'saved reading settings require a verified pre-update backup';
    END IF;
    DROP TABLE reading_settings;
END $$;
