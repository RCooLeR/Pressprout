-- require_no_first_grant_history
ALTER TABLE site_user_grant_changes
DROP CONSTRAINT site_user_grant_changes_version,
MODIFY COLUMN version BIGINT NOT NULL CHECK (version > 1);
