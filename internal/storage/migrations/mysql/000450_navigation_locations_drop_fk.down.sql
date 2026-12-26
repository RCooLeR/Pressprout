ALTER TABLE navigation_locations ADD CONSTRAINT navigation_locations_ibfk_1 FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE;
