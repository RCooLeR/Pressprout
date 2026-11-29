CREATE TABLE analytics_referrer_days (
    site_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id BINARY(16) NOT NULL,
    referrer_host VARBINARY(253) NOT NULL CHECK (referrer_host <> ''),
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,referrer_host),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
