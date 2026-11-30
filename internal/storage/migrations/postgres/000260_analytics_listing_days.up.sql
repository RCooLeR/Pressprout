-- Views of one listing page per site day and host. listing_kind is home, archive, posts, type
-- or term, and listing_ref names the type (namespace/key), the term or the posts page (UUID), else ''.
CREATE TABLE analytics_listing_days (
    site_id UUID NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id UUID NOT NULL,
    listing_kind VARCHAR(16) NOT NULL CHECK (listing_kind IN ('home','archive','posts','type','term')),
    listing_ref VARCHAR(129) NOT NULL,
    locale VARCHAR(35) NOT NULL,
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,listing_kind,listing_ref,locale),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
);
