DO $$
BEGIN
    LOCK TABLE article_seo_focus IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM article_seo_focus) THEN
        RAISE EXCEPTION 'retained editorial keyphrase settings require a verified pre-update backup';
    END IF;
    DROP TABLE article_seo_focus;
END $$;
