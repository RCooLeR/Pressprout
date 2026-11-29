DO $$
BEGIN
  LOCK TABLE analytics_days IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM analytics_days) THEN
    RAISE EXCEPTION 'retained analytics daily statistics require a verified pre-update backup';
  END IF;
  DROP TABLE analytics_days;
END $$;
