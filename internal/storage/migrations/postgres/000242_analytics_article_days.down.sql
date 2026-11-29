DO $$
BEGIN
  LOCK TABLE analytics_article_days IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM analytics_article_days) THEN
    RAISE EXCEPTION 'retained analytics article statistics require a verified pre-update backup';
  END IF;
  DROP TABLE analytics_article_days;
END $$;
