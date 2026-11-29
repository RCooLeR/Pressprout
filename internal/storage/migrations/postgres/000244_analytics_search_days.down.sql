DO $$
BEGIN
  LOCK TABLE analytics_search_days IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM analytics_search_days) THEN
    RAISE EXCEPTION 'retained analytics search statistics require a verified pre-update backup';
  END IF;
  DROP TABLE analytics_search_days;
END $$;
