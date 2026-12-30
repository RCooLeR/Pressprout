CREATE TABLE IF NOT EXISTS network_provisions (
    primary_site_id uuid NOT NULL,
    provision_key character varying(48) COLLATE pg_catalog."C" NOT NULL,
    site_id uuid NOT NULL,
    completed boolean DEFAULT false NOT NULL,
    destination_fingerprint bytea CHECK (destination_fingerprint IS NULL OR octet_length(destination_fingerprint) = 32),
    awaiting_routing boolean DEFAULT false NOT NULL,
    PRIMARY KEY (primary_site_id, provision_key),
    UNIQUE (primary_site_id, site_id),
    UNIQUE (primary_site_id, destination_fingerprint),
    FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id),
    CHECK (NOT completed OR destination_fingerprint IS NOT NULL)
);
