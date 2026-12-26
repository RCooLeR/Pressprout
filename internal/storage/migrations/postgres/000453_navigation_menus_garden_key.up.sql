ALTER TABLE navigation_menus
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT navigation_menus_pkey,
    ADD CONSTRAINT navigation_menus_pkey PRIMARY KEY (site_id, garden_id, locale, menu_key);
