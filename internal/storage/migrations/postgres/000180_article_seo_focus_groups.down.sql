DO $$
BEGIN
    LOCK TABLE article_seo_focus IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM article_seo_focus WHERE related IS NOT NULL OR EXISTS (
        SELECT 1 FROM jsonb_array_elements_text(phrases) AS target(phrase) WHERE octet_length(phrase)>128
    )) THEN
        RAISE EXCEPTION 'retained SEO focus groups or long phrases require a verified pre-update backup';
    END IF;
    ALTER TABLE article_seo_focus DROP COLUMN related;
END $$;
