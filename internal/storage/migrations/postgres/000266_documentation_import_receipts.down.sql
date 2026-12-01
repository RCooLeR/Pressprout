DO $$
BEGIN
  LOCK TABLE documentation_import_receipts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM documentation_import_receipts) THEN
    RAISE EXCEPTION 'retained documentation imports require a verified pre-update backup';
  END IF;
  DROP TABLE documentation_import_receipts;
END $$;
