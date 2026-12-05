CREATE TABLE site_api_key_operations (
site_id BINARY(16) NOT NULL,
key_id BINARY(16) NOT NULL,
operation_id VARBINARY(128) NOT NULL,
semantic_version INT NOT NULL DEFAULT 1 CHECK(semantic_version BETWEEN 1 AND 2147483647),
PRIMARY KEY(site_id,key_id,operation_id),
CONSTRAINT site_api_key_exact_operation_ids CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
FOREIGN KEY(site_id,key_id) REFERENCES site_api_keys(site_id,key_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
