DO $$
BEGIN
    LOCK TABLE article_quality_policies IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM article_quality_policies) THEN
        RAISE EXCEPTION 'retained editorial deadlines or translation baselines require a verified pre-update backup';
    END IF;
    DROP TABLE article_quality_policies;
END $$;
