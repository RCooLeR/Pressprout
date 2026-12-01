CREATE TABLE documentation_import_receipts (
site_id BINARY(16) NOT NULL,
request_id BINARY(16) NOT NULL,
fingerprint VARCHAR(64) NOT NULL,
actor_id BINARY(16) NOT NULL,
receipt LONGTEXT NOT NULL,
PRIMARY KEY(site_id,request_id),
FOREIGN KEY(site_id,actor_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
