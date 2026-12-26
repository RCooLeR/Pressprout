ALTER TABLE navigation_menus
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, garden_id, locale, menu_key);
