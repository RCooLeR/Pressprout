DO $$
BEGIN
  LOCK TABLE mail_attempts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_attempts WHERE connection_key IS NOT NULL) THEN
    RAISE EXCEPTION 'retained SMTP connection aliases require a verified pre-update backup';
  END IF;
  ALTER TABLE mail_attempts DROP COLUMN connection_key;
END $$;
