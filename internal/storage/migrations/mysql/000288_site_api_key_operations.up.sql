CREATE TABLE site_api_key_operations (
site_id BINARY(16) NOT NULL,
key_id BINARY(16) NOT NULL,
operation_id VARBINARY(16) NOT NULL CHECK (operation_id IN ('article','save')),
PRIMARY KEY(site_id,key_id,operation_id),
FOREIGN KEY(site_id,key_id) REFERENCES site_api_keys(site_id,key_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
