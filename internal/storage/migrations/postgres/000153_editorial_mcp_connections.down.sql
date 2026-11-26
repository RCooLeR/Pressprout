DO $$
BEGIN
  LOCK TABLE editorial_mcp_connections IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM editorial_mcp_connections) THEN
    RAISE EXCEPTION 'retained editorial MCP connections require a verified pre-update backup';
  END IF;
  DROP TABLE editorial_mcp_connections;
END $$;
