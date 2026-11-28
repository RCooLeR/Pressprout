DO $$
BEGIN
  LOCK TABLE site_user_preferences IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_user_preferences) THEN
    RAISE EXCEPTION 'retained user editor preferences require a verified pre-update backup';
  END IF;
  DROP TABLE site_user_preferences;
END $$;
