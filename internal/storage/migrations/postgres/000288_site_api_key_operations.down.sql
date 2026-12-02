DO $$
BEGIN
 LOCK TABLE site_api_key_operations IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM site_api_key_operations) THEN
  RAISE EXCEPTION 'retained personal integration key data requires a verified pre-update backup';
 END IF;
 DROP TABLE site_api_key_operations;
END $$;
