CREATE TABLE navigation_menu_term_targets (
site_id BINARY(16) NOT NULL,
term_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
menu_key VARCHAR(64) NOT NULL,
PRIMARY KEY (site_id, term_id, locale, menu_key),
UNIQUE (site_id, locale, menu_key, term_id),
FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE,
FOREIGN KEY (site_id, term_id) REFERENCES taxonomy_terms(site_id, term_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
