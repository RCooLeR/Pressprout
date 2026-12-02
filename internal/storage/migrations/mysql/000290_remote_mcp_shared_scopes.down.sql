-- require_no_remote_mcp_shared_scopes
ALTER TABLE remote_mcp_grants DROP CHECK remote_mcp_shared_scopes, DROP COLUMN grant_format, DROP COLUMN full_read, DROP COLUMN save_draft, ADD CONSTRAINT remote_mcp_legacy_scopes CHECK (share_text OR share_seo OR share_media);
