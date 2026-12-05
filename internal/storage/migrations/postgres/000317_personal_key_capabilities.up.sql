-- A key holds a subset of its owner's capabilities (the site_roles bits) and
-- at most a language. Retired keys from before keep no capabilities.
ALTER TABLE site_api_keys
    DROP COLUMN scope_type_id,
    DROP COLUMN scope_content_id,
    ADD COLUMN capabilities BIGINT NOT NULL DEFAULT 0,
    ADD CONSTRAINT site_api_keys_capabilities CHECK (capabilities BETWEEN 0 AND 8191 AND (revoked_at IS NOT NULL OR capabilities > 0));
