ALTER TABLE navigation_menu_targets ADD CONSTRAINT navigation_menu_targets_ibfk_1 FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE;
