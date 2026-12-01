BEGIN;
LOCK TABLE remote_mcp_pending IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN IF EXISTS (SELECT 1 FROM remote_mcp_pending) THEN RAISE EXCEPTION 'retained remote MCP authorization requires a verified pre-update backup'; END IF; END $$;
DROP TABLE remote_mcp_pending;
COMMIT;
