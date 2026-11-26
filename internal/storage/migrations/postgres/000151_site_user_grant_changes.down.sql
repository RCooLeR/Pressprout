DO $$
BEGIN
  LOCK TABLE site_user_grant_changes IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_user_grant_changes) THEN
    RAISE EXCEPTION 'retained site user grant changes require a verified pre-update backup';
  END IF;
  DROP TABLE site_user_grant_changes;
END $$;
