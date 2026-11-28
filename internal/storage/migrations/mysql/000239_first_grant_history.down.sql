-- require_no_first_grant_history
ALTER TABLE site_user_grant_changes
DROP CHECK site_user_grant_changes_version,
ADD CONSTRAINT site_user_grant_changes_chk_1 CHECK (version > 1);
