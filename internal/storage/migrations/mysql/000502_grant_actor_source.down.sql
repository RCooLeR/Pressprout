-- require_no_oidc_grant_history
ALTER TABLE site_user_grant_changes DROP COLUMN actor_source;
