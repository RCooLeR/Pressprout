DO $$
BEGIN
    LOCK TABLE site_api_keys IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM site_api_keys WHERE revoked_at IS NULL) THEN
        RAISE EXCEPTION 'revoke active personal integration keys before downgrading';
    END IF;
    ALTER TABLE site_api_keys
        DROP CONSTRAINT site_api_keys_capabilities,
        DROP COLUMN capabilities,
        ADD COLUMN scope_type_id UUID,
        ADD COLUMN scope_content_id UUID;
END $$;
