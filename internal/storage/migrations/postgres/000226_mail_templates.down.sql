DO $$
BEGIN
  LOCK TABLE mail_templates IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_templates) THEN
    RAISE EXCEPTION 'retained mail templates require a verified pre-update backup';
  END IF;
  DROP TABLE mail_templates;
END $$;
