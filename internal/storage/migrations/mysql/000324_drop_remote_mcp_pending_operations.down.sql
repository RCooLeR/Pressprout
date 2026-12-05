CREATE TABLE remote_mcp_pending_operations (
 site_id BINARY(16) NOT NULL,
 pending_id BINARY(16) NOT NULL,
 operation_id VARBINARY(128) NOT NULL CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
 semantic_version INT NOT NULL CHECK(semantic_version BETWEEN 1 AND 2147483647),
 PRIMARY KEY(site_id,pending_id,operation_id),
 FOREIGN KEY(site_id,pending_id) REFERENCES remote_mcp_pending(site_id,pending_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
