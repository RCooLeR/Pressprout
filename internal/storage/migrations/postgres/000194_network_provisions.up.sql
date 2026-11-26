CREATE TABLE network_provisions (
primary_site_id UUID NOT NULL,
provision_key VARCHAR(48) COLLATE "C" NOT NULL,
site_id UUID NOT NULL,
completed BOOLEAN NOT NULL DEFAULT FALSE,
destination_fingerprint BYTEA CHECK (destination_fingerprint IS NULL OR OCTET_LENGTH(destination_fingerprint)=32),
PRIMARY KEY (primary_site_id,provision_key),
UNIQUE (primary_site_id,site_id),
UNIQUE (primary_site_id,destination_fingerprint),
FOREIGN KEY (primary_site_id,site_id) REFERENCES network_sites(primary_site_id,site_id),
CHECK (NOT completed OR destination_fingerprint IS NOT NULL)
);
