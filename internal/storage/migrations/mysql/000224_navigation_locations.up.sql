CREATE TABLE navigation_locations (
site_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
location VARCHAR(64) NOT NULL,
menu_key VARCHAR(64) NOT NULL,
PRIMARY KEY (site_id, locale, location),
KEY navigation_locations_menu (site_id, locale, menu_key),
FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
