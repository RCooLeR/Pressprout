DO $$
BEGIN
  LOCK TABLE site_user_devices IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_user_devices) THEN
    RAISE EXCEPTION 'retained sign-in devices require a verified pre-update backup';
  END IF;
  DROP TABLE site_user_devices;
END $$;
