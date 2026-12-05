ALTER TABLE site_user_grant_changes
  DROP CONSTRAINT site_user_grant_changes_version,
  DROP COLUMN before_object_id,
  DROP COLUMN after_object_id,
  ADD CONSTRAINT site_user_grant_changes_version CHECK ((version = 1 AND before_role = '' AND before_locale = '') OR (version > 1 AND before_role <> ''));
