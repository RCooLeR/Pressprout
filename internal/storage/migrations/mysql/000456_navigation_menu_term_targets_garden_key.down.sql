-- require_no_subgarden_navigation_menu_term_targets
ALTER TABLE navigation_menu_term_targets
    DROP FOREIGN KEY navigation_menu_term_targets_ibfk_1,
    DROP PRIMARY KEY,
    DROP KEY site_id,
    ADD PRIMARY KEY (site_id, term_id, locale, menu_key),
    ADD UNIQUE KEY site_id (site_id, locale, menu_key, term_id),
    MODIFY COLUMN garden_id BINARY(16) NULL;
