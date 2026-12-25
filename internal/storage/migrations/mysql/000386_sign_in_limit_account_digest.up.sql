ALTER TABLE sign_in_limits
    ADD COLUMN account_digest BINARY(32) NULL DEFAULT NULL,
    ADD INDEX sign_in_limits_site_account_digest (site_id, account_digest);
