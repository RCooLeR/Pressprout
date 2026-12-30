CREATE TABLE garden_theme_activations (
    site_id uuid NOT NULL,
    garden_id uuid NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    theme_id varchar(128) NOT NULL DEFAULT '',
    theme_version varchar(128) NOT NULL DEFAULT '',
    release_digest char(64) NOT NULL DEFAULT '',
    mode varchar(16) NOT NULL DEFAULT 'override' CHECK (mode IN ('override', 'inherit')),
    actor_id uuid,
    activated_at timestamp(6) with time zone NOT NULL,
    PRIMARY KEY (site_id, garden_id, generation),
    FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE,
    CHECK (
        (mode = 'inherit' AND theme_id = '' AND theme_version = '' AND release_digest = '')
        OR (mode = 'override' AND ((theme_id = '' AND theme_version = '' AND release_digest = '') OR (theme_id <> '' AND theme_version <> '' AND char_length(release_digest) = 64)))
    )
);
