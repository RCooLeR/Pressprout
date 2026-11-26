DO $$
BEGIN
  LOCK TABLE site_user_recovery IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_user_recovery) THEN
    RAISE EXCEPTION 'retained site recovery contacts require a verified pre-update backup';
  END IF;
  DROP TABLE site_user_recovery;
END $$;
