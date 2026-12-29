DO $$
BEGIN
    LOCK TABLE navigation_locations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM navigation_locations WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden navigation locations before downgrading';
    END IF;
    DROP INDEX navigation_locations_menu;
    ALTER TABLE navigation_locations
        DROP CONSTRAINT navigation_locations_garden_menu_fkey,
        DROP CONSTRAINT navigation_locations_pkey,
        ADD CONSTRAINT navigation_locations_pkey PRIMARY KEY (site_id, locale, location),
        ALTER COLUMN garden_id DROP NOT NULL;
    CREATE INDEX navigation_locations_menu ON navigation_locations USING btree (site_id, locale, menu_key);
END $$;
