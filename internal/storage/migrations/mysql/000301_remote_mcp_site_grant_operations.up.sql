CREATE TABLE remote_mcp_site_grant_operations (
 site_id BINARY(16) NOT NULL,
 grant_id BINARY(16) NOT NULL,
 operation_id VARBINARY(128) NOT NULL CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
 semantic_version INT NOT NULL CHECK(semantic_version BETWEEN 1 AND 2147483647),
 PRIMARY KEY(site_id,grant_id,operation_id),
 FOREIGN KEY(site_id,grant_id) REFERENCES remote_mcp_site_grants(site_id,grant_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
