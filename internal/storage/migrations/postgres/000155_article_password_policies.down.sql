DO $$
BEGIN
  LOCK TABLE article_password_policies IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM article_password_policies) THEN
    RAISE EXCEPTION 'retained article password policies require a verified pre-update backup';
  END IF;
  DROP TABLE article_password_policies;
END $$;
