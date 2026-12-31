-- require_no_oidc_grant_history
ALTER TABLE site_user_grant_changes DROP CONSTRAINT site_user_grant_changes_actor_source, MODIFY COLUMN actor_id BINARY(16) NOT NULL;
