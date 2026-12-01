SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
  LOCK TABLE search_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM search_settings) THEN
    RAISE EXCEPTION 'retained search settings require a verified pre-update backup';
  END IF;
  DROP TABLE search_settings;
END $$;
