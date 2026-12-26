ALTER TABLE navigation_menu_audit
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT navigation_menu_audit_pkey,
    ADD CONSTRAINT navigation_menu_audit_pkey PRIMARY KEY (site_id, garden_id, locale, menu_key, version);
