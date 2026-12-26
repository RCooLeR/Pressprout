ALTER TABLE navigation_menu_term_targets
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    DROP KEY site_id,
    ADD PRIMARY KEY (site_id, term_id, garden_id, locale, menu_key),
    ADD UNIQUE KEY site_id (site_id, garden_id, locale, menu_key, term_id),
    ADD CONSTRAINT navigation_menu_term_targets_ibfk_1 FOREIGN KEY (site_id, garden_id, locale, menu_key) REFERENCES navigation_menus(site_id, garden_id, locale, menu_key) ON DELETE CASCADE;
