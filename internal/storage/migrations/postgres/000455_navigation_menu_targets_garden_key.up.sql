ALTER TABLE navigation_menu_targets
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT navigation_menu_targets_pkey,
    DROP CONSTRAINT navigation_menu_targets_site_id_locale_menu_key_content_id_key,
    ADD CONSTRAINT navigation_menu_targets_pkey PRIMARY KEY (site_id, content_id, garden_id, locale, menu_key),
    ADD CONSTRAINT navigation_menu_targets_garden_unique UNIQUE (site_id, garden_id, locale, menu_key, content_id),
    ADD CONSTRAINT navigation_menu_targets_garden_menu_fkey FOREIGN KEY (site_id, garden_id, locale, menu_key) REFERENCES navigation_menus(site_id, garden_id, locale, menu_key) ON DELETE CASCADE;
