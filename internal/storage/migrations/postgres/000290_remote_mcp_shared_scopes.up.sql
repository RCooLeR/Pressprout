DO $$
DECLARE old_name text; matches integer;
BEGIN
 SELECT COUNT(*),MIN(conname::text) INTO matches,old_name FROM pg_constraint
 WHERE conrelid='remote_mcp_grants'::regclass AND contype='c'
 AND regexp_replace(lower(pg_get_expr(conbin,conrelid)),'[()"[:space:]]','','g')='share_textorshare_seoorshare_media';
 IF matches<>1 THEN RAISE EXCEPTION 'expected one owned remote MCP legacy scope constraint'; END IF;
 EXECUTE format('ALTER TABLE remote_mcp_grants DROP CONSTRAINT %I, ADD COLUMN grant_format SMALLINT NOT NULL DEFAULT 1, ADD COLUMN full_read BOOLEAN NOT NULL DEFAULT FALSE, ADD COLUMN save_draft BOOLEAN NOT NULL DEFAULT FALSE, ADD CONSTRAINT remote_mcp_shared_scopes CHECK ((grant_format=1 AND NOT full_read AND NOT save_draft AND (share_text OR share_seo OR share_media)) OR (grant_format=2 AND full_read))',old_name);
END $$;
