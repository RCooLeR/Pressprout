DROP INDEX navigation_locations_menu;
ALTER TABLE navigation_locations
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT navigation_locations_pkey,
    ADD CONSTRAINT navigation_locations_pkey PRIMARY KEY (site_id, garden_id, locale, location),
    ADD CONSTRAINT navigation_locations_garden_menu_fkey FOREIGN KEY (site_id, garden_id, locale, menu_key) REFERENCES navigation_menus(site_id, garden_id, locale, menu_key) ON DELETE CASCADE;
CREATE INDEX navigation_locations_menu ON navigation_locations USING btree (site_id, garden_id, locale, menu_key);
