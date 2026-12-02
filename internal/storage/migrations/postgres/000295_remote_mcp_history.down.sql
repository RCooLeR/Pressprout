DO $$
BEGIN
 LOCK TABLE remote_mcp_grants,remote_mcp_pending IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM remote_mcp_grants WHERE read_history OR grant_format=3) OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%article:history%') THEN RAISE EXCEPTION 'retained history OAuth authority requires a verified pre-update backup'; END IF;
 ALTER TABLE remote_mcp_grants DROP CONSTRAINT remote_mcp_history_scopes, DROP COLUMN read_history, ADD CONSTRAINT remote_mcp_shared_scopes CHECK ((grant_format=1 AND NOT full_read AND NOT save_draft AND (share_text OR share_seo OR share_media)) OR (grant_format=2 AND full_read));
END $$;
