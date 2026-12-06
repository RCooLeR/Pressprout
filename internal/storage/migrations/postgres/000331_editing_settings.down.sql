SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
 LOCK TABLE editing_settings IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM editing_settings WHERE exclusive_editing) THEN
  RAISE EXCEPTION 'retained exclusive editing settings require a verified pre-update backup';
 END IF;
 DROP TABLE editing_settings;
END $$;
