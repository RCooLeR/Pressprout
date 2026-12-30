CREATE TABLE IF NOT EXISTS network_sites (
    primary_site_id uuid NOT NULL,
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    display_name character varying(120) NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    PRIMARY KEY (primary_site_id, site_id),
    UNIQUE (primary_site_id, host_id),
    FOREIGN KEY (primary_site_id) REFERENCES network_directory(primary_site_id)
);
