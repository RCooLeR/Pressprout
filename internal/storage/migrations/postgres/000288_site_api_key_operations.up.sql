CREATE TABLE site_api_key_operations (
site_id UUID NOT NULL,
key_id UUID NOT NULL,
operation_id VARCHAR(16) COLLATE "C" NOT NULL CHECK (operation_id IN ('article','save')),
PRIMARY KEY(site_id,key_id,operation_id),
FOREIGN KEY(site_id,key_id) REFERENCES site_api_keys(site_id,key_id) ON DELETE CASCADE
);
