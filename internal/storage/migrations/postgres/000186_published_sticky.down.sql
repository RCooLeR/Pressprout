DO $$
BEGIN
    LOCK TABLE article_revisions, published_items IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM article_revisions WHERE CASE WHEN body IS JSON OBJECT THEN
        body::json->>'format' = 'pressprout.blocks' AND body::json->'sticky' IS NOT NULL ELSE FALSE END)
    THEN
        RAISE EXCEPTION 'retained sticky post settings require a verified pre-update backup';
    END IF;
    ALTER TABLE published_items DROP COLUMN sticky;
END $$;
