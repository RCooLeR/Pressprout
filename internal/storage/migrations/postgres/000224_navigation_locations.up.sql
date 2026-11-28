CREATE TABLE navigation_locations (
site_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
location VARCHAR(64) COLLATE "C" NOT NULL,
menu_key VARCHAR(64) COLLATE "C" NOT NULL,
PRIMARY KEY (site_id, locale, location),
FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE
);
CREATE INDEX navigation_locations_menu ON navigation_locations(site_id, locale, menu_key);
