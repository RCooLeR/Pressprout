DO $$
BEGIN
    LOCK TABLE reading_posts_pages IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM reading_posts_pages) THEN
        RAISE EXCEPTION 'saved posts pages require a verified pre-update backup';
    END IF;
    DROP TABLE reading_posts_pages;
END $$;
