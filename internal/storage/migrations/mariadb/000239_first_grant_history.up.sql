ALTER TABLE site_user_grant_changes
MODIFY COLUMN version BIGINT NOT NULL,
ADD CONSTRAINT site_user_grant_changes_version CHECK ((version = 1 AND before_role = '' AND before_locale = '' AND before_object_id IS NULL) OR (version > 1 AND before_role <> ''));
