CREATE TABLE garden_theme_activations (
    site_id BINARY(16) NOT NULL,
    garden_id BINARY(16) NOT NULL,
    generation BIGINT NOT NULL,
    theme_id VARCHAR(128) NOT NULL DEFAULT '',
    theme_version VARCHAR(128) NOT NULL DEFAULT '',
    release_digest CHAR(64) NOT NULL DEFAULT '',
    mode VARCHAR(16) NOT NULL DEFAULT 'override',
    actor_id BINARY(16) DEFAULT NULL,
    activated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, garden_id, generation),
    FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE,
    CHECK (generation > 0),
    CHECK (mode IN ('override', 'inherit')),
    CHECK (
        (mode = 'inherit' AND theme_id = '' AND theme_version = '' AND release_digest = '')
        OR (mode = 'override' AND ((theme_id = '' AND theme_version = '' AND release_digest = '') OR (theme_id <> '' AND theme_version <> '' AND CHAR_LENGTH(release_digest) = 64)))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
