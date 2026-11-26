CREATE TABLE federated_identities (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
identity_digest VARBINARY(32) NOT NULL CHECK (OCTET_LENGTH(identity_digest)=32),
PRIMARY KEY (site_id,identity_digest),
UNIQUE (site_id,user_id),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
