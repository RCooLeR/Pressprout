DO $$
BEGIN
 LOCK TABLE site_api_key_admission IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM site_api_key_admission) THEN
  RAISE EXCEPTION 'retained personal integration key data requires a verified pre-update backup';
 END IF;
 DROP TABLE site_api_key_admission;
END $$;
