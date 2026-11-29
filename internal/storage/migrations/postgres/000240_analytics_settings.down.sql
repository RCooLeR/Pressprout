DO $$
BEGIN
  LOCK TABLE analytics_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM analytics_settings) THEN
    RAISE EXCEPTION 'retained analytics settings require a verified pre-update backup';
  END IF;
  DROP TABLE analytics_settings;
END $$;
