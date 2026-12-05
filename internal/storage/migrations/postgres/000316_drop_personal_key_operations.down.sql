CREATE TABLE site_api_key_operations (
site_id UUID NOT NULL,
key_id UUID NOT NULL,
operation_id VARCHAR(128) COLLATE "C" NOT NULL CONSTRAINT site_api_key_exact_operation_ids CHECK(OCTET_LENGTH(operation_id) BETWEEN 1 AND 128),
semantic_version INTEGER NOT NULL DEFAULT 1 CHECK(semantic_version BETWEEN 1 AND 2147483647),
PRIMARY KEY(site_id,key_id,operation_id),
FOREIGN KEY(site_id,key_id) REFERENCES site_api_keys(site_id,key_id) ON DELETE CASCADE
);
