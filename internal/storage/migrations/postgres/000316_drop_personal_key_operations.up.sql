-- Personal keys carry capabilities instead of operation lists. Refuse the
-- upgrade while a key is still active: revoke it first.
DO $$
BEGIN
    LOCK TABLE site_api_keys IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM site_api_keys WHERE revoked_at IS NULL) THEN
        RAISE EXCEPTION 'revoke active personal integration keys before upgrading';
    END IF;
    DROP TABLE site_api_key_operations;
END $$;
