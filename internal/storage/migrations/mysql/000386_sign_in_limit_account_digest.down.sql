ALTER TABLE sign_in_limits
    DROP INDEX sign_in_limits_site_account_digest,
    DROP COLUMN account_digest;
