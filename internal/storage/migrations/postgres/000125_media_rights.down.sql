DO $$
BEGIN
  LOCK TABLE media_rights IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM media_rights) THEN
    RAISE EXCEPTION 'retained media rights require a verified pre-update backup';
  END IF;
  DROP TABLE media_rights;
END $$;
