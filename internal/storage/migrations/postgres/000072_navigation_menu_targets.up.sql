CREATE TABLE navigation_menu_targets (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
menu_key VARCHAR(64) COLLATE "C" NOT NULL,
PRIMARY KEY (site_id, content_id, locale, menu_key),
UNIQUE (site_id, locale, menu_key, content_id),
FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE,
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);
