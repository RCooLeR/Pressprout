DO $$
BEGIN
  LOCK TABLE analytics_referrer_days IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM analytics_referrer_days) THEN
    RAISE EXCEPTION 'retained analytics referrer statistics require a verified pre-update backup';
  END IF;
  DROP TABLE analytics_referrer_days;
END $$;
