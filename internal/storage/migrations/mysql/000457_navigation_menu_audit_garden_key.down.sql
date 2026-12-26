-- require_no_subgarden_navigation_menu_audit
ALTER TABLE navigation_menu_audit
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, locale, menu_key, version),
    MODIFY COLUMN garden_id BINARY(16) NULL;
