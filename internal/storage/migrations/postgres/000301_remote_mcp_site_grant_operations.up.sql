CREATE TABLE remote_mcp_site_grant_operations (
 site_id UUID NOT NULL,
 grant_id UUID NOT NULL,
 operation_id VARCHAR(128) COLLATE "C" NOT NULL CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
 semantic_version INTEGER NOT NULL CHECK(semantic_version BETWEEN 1 AND 2147483647),
 PRIMARY KEY(site_id,grant_id,operation_id),
 FOREIGN KEY(site_id,grant_id) REFERENCES remote_mcp_site_grants(site_id,grant_id) ON DELETE CASCADE
);
