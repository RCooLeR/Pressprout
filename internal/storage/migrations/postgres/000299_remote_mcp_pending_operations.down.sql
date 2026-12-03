DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM remote_mcp_pending_operations) OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%admin:%') THEN RAISE EXCEPTION 'retained site operation requests require a verified pre-update backup'; END IF;
 DROP TABLE remote_mcp_pending_operations;
END $$;
