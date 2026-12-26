ALTER TABLE navigation_menu_term_targets
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT navigation_menu_term_targets_pkey,
    DROP CONSTRAINT navigation_menu_term_targets_site_id_locale_menu_key_term_i_key,
    ADD CONSTRAINT navigation_menu_term_targets_pkey PRIMARY KEY (site_id, term_id, garden_id, locale, menu_key),
    ADD CONSTRAINT navigation_menu_term_targets_garden_unique UNIQUE (site_id, garden_id, locale, menu_key, term_id),
    ADD CONSTRAINT navigation_menu_term_targets_garden_menu_fkey FOREIGN KEY (site_id, garden_id, locale, menu_key) REFERENCES navigation_menus(site_id, garden_id, locale, menu_key) ON DELETE CASCADE;
