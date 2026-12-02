-- require_no_remote_mcp_history
ALTER TABLE remote_mcp_grants DROP CHECK remote_mcp_history_scopes, DROP COLUMN read_history, ADD CONSTRAINT remote_mcp_shared_scopes CHECK ((grant_format=1 AND NOT full_read AND NOT save_draft AND (share_text OR share_seo OR share_media)) OR (grant_format=2 AND full_read));
