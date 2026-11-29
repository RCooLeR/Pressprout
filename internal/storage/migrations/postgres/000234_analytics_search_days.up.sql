CREATE TABLE analytics_search_days (
    site_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id UUID NOT NULL,
    locale VARCHAR(35) COLLATE "C" NOT NULL,
    term VARCHAR(256) COLLATE "C" NOT NULL CHECK (term <> '' AND octet_length(term) <= 256),
    searches BIGINT NOT NULL CHECK (searches > 0),
    empty_searches BIGINT NOT NULL CHECK (empty_searches >= 0),
    CHECK (empty_searches <= searches),
    PRIMARY KEY (site_id,utc_day,host_id,locale,term),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
);
