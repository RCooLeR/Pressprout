DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM remote_mcp_site_grant_operations) THEN RAISE EXCEPTION 'retained site grant operation permissions require a verified pre-update backup'; END IF;
 DROP TABLE remote_mcp_site_grant_operations;
END $$;
