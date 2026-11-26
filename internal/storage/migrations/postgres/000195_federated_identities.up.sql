CREATE TABLE federated_identities (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
identity_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(identity_digest)=32),
PRIMARY KEY (site_id,identity_digest),
UNIQUE (site_id,user_id),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id)
);
