DO $$
BEGIN
 LOCK TABLE remote_mcp_grants,remote_mcp_pending IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM remote_mcp_grants WHERE grant_format<>1 OR full_read OR save_draft)
 OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%article:full-read%' OR requested_scopes LIKE '%article:save%') THEN
  RAISE EXCEPTION 'retained shared article OAuth authority requires a verified pre-update backup';
 END IF;
 ALTER TABLE remote_mcp_grants DROP CONSTRAINT remote_mcp_shared_scopes, DROP COLUMN grant_format, DROP COLUMN full_read, DROP COLUMN save_draft,
 ADD CONSTRAINT remote_mcp_legacy_scopes CHECK(share_text OR share_seo OR share_media);
END $$;
