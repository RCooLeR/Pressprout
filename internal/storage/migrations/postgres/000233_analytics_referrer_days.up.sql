CREATE TABLE analytics_referrer_days (
    site_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id UUID NOT NULL,
    referrer_host VARCHAR(253) COLLATE "C" NOT NULL CHECK (referrer_host <> '' AND octet_length(referrer_host) <= 253),
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,referrer_host),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
);
