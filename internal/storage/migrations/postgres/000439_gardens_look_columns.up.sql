ALTER TABLE gardens
    ADD COLUMN layout_key VARCHAR(64) COLLATE "C" NOT NULL DEFAULT '',
    ADD COLUMN token_set VARCHAR(64) COLLATE "C" NOT NULL DEFAULT '',
    ADD COLUMN navigation_mode VARCHAR(8) COLLATE "C" NOT NULL DEFAULT '',
    ADD COLUMN menu_key VARCHAR(48) COLLATE "C" NOT NULL DEFAULT '',
    ADD CONSTRAINT gardens_nav_mode_check CHECK (navigation_mode IN ('','tree','menu','none')),
    ADD CONSTRAINT gardens_nav_menu_check CHECK ((navigation_mode = 'menu') = (menu_key <> ''));
