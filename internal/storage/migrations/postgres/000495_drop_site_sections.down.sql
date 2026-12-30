CREATE TABLE IF NOT EXISTS site_sections (
    site_id uuid NOT NULL,
    garden_id uuid NOT NULL,
    section_key varchar(48) COLLATE "C" NOT NULL,
    root_group_id uuid NOT NULL,
    layout_key varchar(64) COLLATE "C" NOT NULL DEFAULT '',
    token_set varchar(64) COLLATE "C" NOT NULL DEFAULT '',
    navigation_mode varchar(8) COLLATE "C" NOT NULL DEFAULT '' CHECK (navigation_mode IN ('','tree','menu','none')),
    menu_key varchar(48) COLLATE "C" NOT NULL DEFAULT '',
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_by uuid NOT NULL,
    updated_at timestamp(6) with time zone NOT NULL,
    CONSTRAINT site_sections_pkey PRIMARY KEY (site_id, garden_id, section_key),
    UNIQUE (site_id, root_group_id),
    FOREIGN KEY (site_id, root_group_id) REFERENCES page_tree(site_id, translation_group_id),
    CHECK ((navigation_mode = 'menu') = (menu_key <> ''))
);
