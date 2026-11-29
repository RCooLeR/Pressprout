CREATE TABLE analytics_search_days (
    site_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id BINARY(16) NOT NULL,
    locale VARBINARY(35) NOT NULL,
    term VARBINARY(256) NOT NULL CHECK (term <> ''),
    searches BIGINT NOT NULL CHECK (searches > 0),
    empty_searches BIGINT NOT NULL CHECK (empty_searches >= 0),
    CHECK (empty_searches <= searches),
    PRIMARY KEY (site_id,utc_day,host_id,locale,term),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
