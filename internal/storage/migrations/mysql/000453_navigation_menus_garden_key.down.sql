-- require_no_subgarden_navigation_menus
ALTER TABLE navigation_menus
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, locale, menu_key),
    MODIFY COLUMN garden_id BINARY(16) NULL;
