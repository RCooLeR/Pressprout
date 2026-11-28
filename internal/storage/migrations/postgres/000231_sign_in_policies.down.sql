DO $$
BEGIN
  LOCK TABLE sign_in_policies IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM sign_in_policies) THEN
    RAISE EXCEPTION 'retained sign-in limits require a verified pre-update backup';
  END IF;
  DROP TABLE sign_in_policies;
END $$;
