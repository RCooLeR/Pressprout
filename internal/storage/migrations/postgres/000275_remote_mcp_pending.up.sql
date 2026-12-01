CREATE TABLE remote_mcp_pending (
 site_id UUID NOT NULL,
 config_digest BYTEA NOT NULL,
 config_generation BIGINT NOT NULL CHECK (config_generation > 0),
 pending_id UUID NOT NULL,
 browser_digest BYTEA NOT NULL,
 client_id VARCHAR(128) NOT NULL,
 redirect_uri VARCHAR(1024) NOT NULL,
 resource_uri VARCHAR(1024) NOT NULL,
 challenge CHAR(43) NOT NULL,
 requested_scopes VARCHAR(512) NOT NULL,
 client_state VARCHAR(512),
 created_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (site_id,pending_id),
 CHECK (expires_at > created_at)
);
