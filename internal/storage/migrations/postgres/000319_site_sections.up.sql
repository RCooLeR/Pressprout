-- A site section gives a page tree subtree its own theme layout family, token
-- set and navigation. An empty value inherits from the nearest enclosing
-- section, then the theme default. Its title and URL are the root page's.
CREATE TABLE site_sections (
    site_id UUID NOT NULL,
    section_key VARCHAR(48) COLLATE "C" NOT NULL,
    root_group_id UUID NOT NULL,
    layout_key VARCHAR(64) COLLATE "C" NOT NULL DEFAULT '',
    token_set VARCHAR(64) COLLATE "C" NOT NULL DEFAULT '',
    navigation_mode VARCHAR(8) COLLATE "C" NOT NULL DEFAULT '' CHECK (navigation_mode IN ('','tree','menu','none')),
    menu_key VARCHAR(48) COLLATE "C" NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_by UUID NOT NULL,
    updated_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
    PRIMARY KEY (site_id, section_key),
    UNIQUE (site_id, root_group_id),
    FOREIGN KEY (site_id, root_group_id) REFERENCES page_tree(site_id, translation_group_id),
    CHECK ((navigation_mode = 'menu') = (menu_key <> ''))
);
