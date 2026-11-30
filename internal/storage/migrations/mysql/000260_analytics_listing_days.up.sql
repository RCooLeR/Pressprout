-- Views of one listing page per site day and host. listing_kind is home, archive, posts, type
-- or term, and listing_ref names the type (namespace/key), the term or the posts page (UUID), else ''.
CREATE TABLE analytics_listing_days (
    site_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id BINARY(16) NOT NULL,
    listing_kind VARBINARY(16) NOT NULL CHECK (listing_kind IN ('home','archive','posts','type','term')),
    listing_ref VARBINARY(129) NOT NULL,
    locale VARBINARY(35) NOT NULL,
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,listing_kind,listing_ref,locale),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
