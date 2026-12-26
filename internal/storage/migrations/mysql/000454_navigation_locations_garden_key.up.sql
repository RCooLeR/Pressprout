ALTER TABLE navigation_locations
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    DROP KEY navigation_locations_menu,
    ADD PRIMARY KEY (site_id, garden_id, locale, location),
    ADD KEY navigation_locations_menu (site_id, garden_id, locale, menu_key),
    ADD CONSTRAINT navigation_locations_ibfk_1 FOREIGN KEY (site_id, garden_id, locale, menu_key) REFERENCES navigation_menus(site_id, garden_id, locale, menu_key) ON DELETE CASCADE;
