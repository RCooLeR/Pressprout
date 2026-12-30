CREATE TABLE IF NOT EXISTS site_sections (
    site_id BINARY(16) NOT NULL,
    garden_id BINARY(16) NOT NULL,
    section_key VARCHAR(48) NOT NULL,
    root_group_id BINARY(16) NOT NULL,
    layout_key VARCHAR(64) NOT NULL DEFAULT '',
    token_set VARCHAR(64) NOT NULL DEFAULT '',
    navigation_mode VARCHAR(8) NOT NULL DEFAULT '',
    menu_key VARCHAR(48) NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    updated_by BINARY(16) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, garden_id, section_key),
    UNIQUE KEY site_sections_root (site_id, root_group_id),
    FOREIGN KEY (site_id, root_group_id) REFERENCES page_tree(site_id, translation_group_id),
    CHECK (navigation_mode IN ('','tree','menu','none')),
    CHECK (version > 0),
    CHECK ((navigation_mode = 'menu') = (menu_key <> ''))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
