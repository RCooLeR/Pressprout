-- A client ID metadata document URL is a client ID of up to 1024 bytes.
ALTER TABLE remote_mcp_pending MODIFY COLUMN client_id VARCHAR(1024) NOT NULL;
