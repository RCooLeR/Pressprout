DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM remote_mcp_site_grants) THEN RAISE EXCEPTION 'retained site operation grants require a verified pre-update backup'; END IF;
 DROP TABLE remote_mcp_site_grants;
END $$;
