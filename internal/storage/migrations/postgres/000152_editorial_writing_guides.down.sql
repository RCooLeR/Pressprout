DO $$
BEGIN
  LOCK TABLE editorial_writing_guides IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM editorial_writing_guides) THEN
    RAISE EXCEPTION 'retained editorial writing guides require a verified pre-update backup';
  END IF;
  DROP TABLE editorial_writing_guides;
END $$;
