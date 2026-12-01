DO $$
BEGIN
  LOCK TABLE mail_attempts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_attempts WHERE provider_receipt IS NOT NULL) THEN
    RAISE EXCEPTION 'retained provider receipts require a verified pre-update backup';
  END IF;
  ALTER TABLE mail_attempts DROP CONSTRAINT mail_attempt_receipt_pair, DROP COLUMN provider_receipt, DROP COLUMN provider;
END $$;
