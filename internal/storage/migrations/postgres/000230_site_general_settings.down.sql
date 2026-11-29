DO $$
BEGIN
  LOCK TABLE site_general_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_general_settings) THEN
    RAISE EXCEPTION 'retained general settings require a verified pre-update backup';
  END IF;
  DROP TABLE site_general_settings;
END $$;
