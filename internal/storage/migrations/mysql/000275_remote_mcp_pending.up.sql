CREATE TABLE remote_mcp_pending (
 site_id BINARY(16) NOT NULL,
 config_digest BINARY(32) NOT NULL,
 config_generation BIGINT NOT NULL CHECK (config_generation > 0),
 pending_id BINARY(16) NOT NULL,
 browser_digest BINARY(32) NOT NULL,
 client_id VARCHAR(128) NOT NULL,
 redirect_uri VARCHAR(1024) NOT NULL,
 resource_uri VARCHAR(1024) NOT NULL,
 challenge CHAR(43) NOT NULL,
 requested_scopes VARCHAR(512) NOT NULL,
 client_state VARCHAR(512),
 created_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 PRIMARY KEY (site_id,pending_id),
 CHECK (expires_at > created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
