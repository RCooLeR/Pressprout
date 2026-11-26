DO $$
BEGIN
  LOCK TABLE editorial_review_comments IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM editorial_review_comments) THEN
    RAISE EXCEPTION 'retained editorial review comments require a verified pre-update backup';
  END IF;
  DROP TABLE editorial_review_comments;
END $$;

