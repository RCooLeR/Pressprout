CREATE TABLE not_found_hits (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    normalized_path VARCHAR(512) COLLATE "C" NOT NULL CHECK (octet_length(normalized_path) <= 512),
    hits BIGINT NOT NULL,
    last_seen TIMESTAMPTZ(6) NOT NULL,
    PRIMARY KEY (site_id,host_id,utc_day,normalized_path),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES not_found_days(site_id,utc_day,host_id) ON DELETE CASCADE
);
