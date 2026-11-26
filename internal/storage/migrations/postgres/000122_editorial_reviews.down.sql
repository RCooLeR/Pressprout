DO $$
BEGIN
  LOCK TABLE editorial_reviews IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM editorial_reviews) THEN
    RAISE EXCEPTION 'retained editorial reviews require a verified pre-update backup';
  END IF;
  DROP TABLE editorial_reviews;
END $$;

