DO $$
BEGIN
  LOCK TABLE mail_reconciliations IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_reconciliations) THEN
    RAISE EXCEPTION 'retained mail reconciliations require a verified pre-update backup';
  END IF;
  DROP TABLE mail_reconciliations;
END $$;
