DO $$
BEGIN
    LOCK TABLE reading_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM reading_settings WHERE feed_items<>20 OR feed_content<>'links') THEN
        RAISE EXCEPTION 'saved feed preferences require a verified pre-update backup';
    END IF;
    ALTER TABLE reading_settings DROP COLUMN feed_items, DROP COLUMN feed_content;
END $$;
