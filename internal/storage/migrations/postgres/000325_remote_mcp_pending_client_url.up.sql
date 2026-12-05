-- A client ID metadata document URL is a client ID of up to 1024 bytes.
ALTER TABLE remote_mcp_pending ALTER COLUMN client_id TYPE VARCHAR(1024);
