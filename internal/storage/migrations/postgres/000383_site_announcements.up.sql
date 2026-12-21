CREATE TABLE site_announcements (
    site_id UUID NOT NULL,
    version BIGINT NOT NULL,
    items JSONB NOT NULL,
    PRIMARY KEY (site_id)
);
