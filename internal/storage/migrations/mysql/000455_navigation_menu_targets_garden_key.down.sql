-- require_no_subgarden_navigation_menu_targets
ALTER TABLE navigation_menu_targets
    DROP FOREIGN KEY navigation_menu_targets_ibfk_1,
    DROP PRIMARY KEY,
    DROP KEY site_id,
    ADD PRIMARY KEY (site_id, content_id, locale, menu_key),
    ADD UNIQUE KEY site_id (site_id, locale, menu_key, content_id),
    MODIFY COLUMN garden_id BINARY(16) NULL;
