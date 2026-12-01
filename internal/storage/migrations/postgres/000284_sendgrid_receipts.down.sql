DO $$ BEGIN
  LOCK TABLE mail_attempts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_attempts WHERE provider='sendgrid') THEN
    RAISE EXCEPTION 'retained SendGrid receipts require a verified pre-update backup';
  END IF;
  ALTER TABLE mail_attempts DROP CONSTRAINT mail_attempt_receipt_pair, ADD CONSTRAINT mail_attempt_receipt_pair CHECK ((provider IS NULL AND provider_receipt IS NULL) OR (provider IS NOT NULL AND provider IN ('ses','postmark','mailgun') AND provider_receipt IS NOT NULL AND provider_receipt<>'' AND outcome='accepted'));
END $$;
