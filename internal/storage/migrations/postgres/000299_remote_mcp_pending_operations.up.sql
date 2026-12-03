CREATE TABLE remote_mcp_pending_operations (
 site_id UUID NOT NULL,
 pending_id UUID NOT NULL,
 operation_id VARCHAR(128) COLLATE "C" NOT NULL CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
 semantic_version INTEGER NOT NULL CHECK(semantic_version BETWEEN 1 AND 2147483647),
 PRIMARY KEY(site_id,pending_id,operation_id),
 FOREIGN KEY(site_id,pending_id) REFERENCES remote_mcp_pending(site_id,pending_id) ON DELETE CASCADE
);
