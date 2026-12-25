ALTER TABLE sign_in_limits
    ADD COLUMN account_digest bytea CHECK (account_digest IS NULL OR octet_length(account_digest) = 32);
CREATE INDEX sign_in_limits_site_account_digest ON sign_in_limits (site_id, account_digest) WHERE account_digest IS NOT NULL;
