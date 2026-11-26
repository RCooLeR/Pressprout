CREATE TABLE navigation_menu_term_targets (
site_id UUID NOT NULL,
term_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
menu_key VARCHAR(64) COLLATE "C" NOT NULL,
PRIMARY KEY (site_id, term_id, locale, menu_key),
UNIQUE (site_id, locale, menu_key, term_id),
FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE,
FOREIGN KEY (site_id, term_id) REFERENCES taxonomy_terms(site_id, term_id)
);
