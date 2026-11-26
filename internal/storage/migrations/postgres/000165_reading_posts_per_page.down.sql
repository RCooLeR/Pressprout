DO $$
BEGIN
    LOCK TABLE reading_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM reading_settings WHERE posts_per_page<>20) THEN
        RAISE EXCEPTION 'saved posts page size requires a verified pre-update backup';
    END IF;
    ALTER TABLE reading_settings DROP COLUMN posts_per_page;
END $$;
