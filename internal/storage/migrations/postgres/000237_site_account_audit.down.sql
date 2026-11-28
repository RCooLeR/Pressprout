DO $$
BEGIN
  LOCK TABLE site_account_audit IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_account_audit) THEN
    RAISE EXCEPTION 'retained account audit entries require a verified pre-update backup';
  END IF;
  DROP TABLE site_account_audit;
END $$;
