DO $$
BEGIN
  LOCK TABLE site_mail_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_mail_settings) THEN
    RAISE EXCEPTION 'retained mail settings require a verified pre-update backup';
  END IF;
  DROP TABLE site_mail_settings;
END $$;
