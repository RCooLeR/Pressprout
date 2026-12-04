SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
 LOCK TABLE consent_policies IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM consent_policies) THEN
  RAISE EXCEPTION 'retained consent data requires a verified pre-update backup';
 END IF;
 DROP TABLE consent_policies;
END $$;
