DO $$
BEGIN
  LOCK TABLE site_user_grant_changes IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_user_grant_changes WHERE version = 1) THEN
    RAISE EXCEPTION 'retained first grant history requires a verified pre-update backup';
  END IF;
  ALTER TABLE site_user_grant_changes
  DROP CONSTRAINT site_user_grant_changes_version,
  ADD CONSTRAINT site_user_grant_changes_version_check CHECK (version > 1);
END $$;
