CREATE TABLE feed_changes (
    site_id BINARY(16) NOT NULL,
    locale VARCHAR(64) NOT NULL,
    type_id BINARY(16) NOT NULL,
    changed_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id,locale,type_id)
) ENGINE=InnoDB;
