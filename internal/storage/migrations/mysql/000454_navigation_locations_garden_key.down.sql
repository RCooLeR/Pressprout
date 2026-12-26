-- require_no_subgarden_navigation_locations
ALTER TABLE navigation_locations
    DROP FOREIGN KEY navigation_locations_ibfk_1,
    DROP PRIMARY KEY,
    DROP KEY navigation_locations_menu,
    ADD PRIMARY KEY (site_id, locale, location),
    ADD KEY navigation_locations_menu (site_id, locale, menu_key),
    MODIFY COLUMN garden_id BINARY(16) NULL;
