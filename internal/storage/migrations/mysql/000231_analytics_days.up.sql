CREATE TABLE analytics_days (
    site_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id BINARY(16) NOT NULL,
    views BIGINT NOT NULL DEFAULT 0 CHECK (views >= 0),
    referred_views BIGINT NOT NULL DEFAULT 0 CHECK (referred_views >= 0),
    direct_views BIGINT NOT NULL DEFAULT 0 CHECK (direct_views >= 0),
    internal_views BIGINT NOT NULL DEFAULT 0 CHECK (internal_views >= 0),
    other_referrer_views BIGINT NOT NULL DEFAULT 0 CHECK (other_referrer_views >= 0),
    searches BIGINT NOT NULL DEFAULT 0 CHECK (searches >= 0),
    empty_searches BIGINT NOT NULL DEFAULT 0 CHECK (empty_searches >= 0),
    other_searches BIGINT NOT NULL DEFAULT 0 CHECK (other_searches >= 0),
    bot_requests BIGINT NOT NULL DEFAULT 0 CHECK (bot_requests >= 0),
    PRIMARY KEY (site_id,utc_day,host_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
