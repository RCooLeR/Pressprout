CREATE TABLE feed_changes (
    site_id UUID NOT NULL,
    locale VARCHAR(64) NOT NULL,
    type_id UUID NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id,locale,type_id)
);
