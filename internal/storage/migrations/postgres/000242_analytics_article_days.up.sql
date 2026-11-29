CREATE TABLE analytics_article_days (
    site_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id UUID NOT NULL,
    content_id UUID NOT NULL,
    locale VARCHAR(35) COLLATE "C" NOT NULL,
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,content_id),
    UNIQUE (site_id,content_id,utc_day,host_id),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
);
