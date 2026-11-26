CREATE TABLE not_found_days (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    PRIMARY KEY (site_id,utc_day,host_id)
);
