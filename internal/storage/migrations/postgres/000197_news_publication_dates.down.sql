DO $$
BEGIN
    LOCK TABLE news_publication_dates IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM news_publication_dates) THEN
        RAISE EXCEPTION 'retained news publication dates require a verified pre-update backup';
    END IF;
    DROP TABLE news_publication_dates;
END $$;
