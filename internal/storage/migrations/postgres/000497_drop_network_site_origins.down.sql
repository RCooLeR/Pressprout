CREATE TABLE IF NOT EXISTS network_site_origins (
    origin character varying(267) COLLATE pg_catalog."C" NOT NULL,
    primary_site_id uuid NOT NULL,
    site_id uuid NOT NULL,
    origin_role character varying(8) NOT NULL CHECK ((origin_role = 'public' AND octet_length(origin_role) = 6) OR (origin_role = 'desk' AND octet_length(origin_role) = 4)),
    PRIMARY KEY (origin),
    UNIQUE (primary_site_id, site_id, origin_role),
    FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id)
);
