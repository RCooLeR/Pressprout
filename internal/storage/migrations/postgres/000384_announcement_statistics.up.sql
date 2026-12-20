CREATE TABLE announcement_statistics (
    site_id UUID NOT NULL,
    announcement_id UUID NOT NULL,
    views BIGINT NOT NULL,
    clicks BIGINT NOT NULL,
    dismissals BIGINT NOT NULL,
    viewers BIGINT NOT NULL,
    clickers BIGINT NOT NULL,
    dismissers BIGINT NOT NULL,
    PRIMARY KEY (site_id, announcement_id)
);
