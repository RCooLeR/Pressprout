DROP INDEX IF EXISTS sign_in_limits_site_account_digest;
ALTER TABLE sign_in_limits DROP COLUMN IF EXISTS account_digest;
