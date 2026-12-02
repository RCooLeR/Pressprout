SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
  LOCK TABLE measurement_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM measurement_settings) THEN
    RAISE EXCEPTION 'retained measurement settings require a verified pre-update backup';
  END IF;
  DROP TABLE measurement_settings;
END $$;
