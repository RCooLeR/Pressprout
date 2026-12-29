DO $$
BEGIN
    LOCK TABLE navigation_menus IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM navigation_menus WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden navigation menus before downgrading';
    END IF;
    ALTER TABLE navigation_menus
        DROP CONSTRAINT navigation_menus_pkey,
        ADD CONSTRAINT navigation_menus_pkey PRIMARY KEY (site_id, locale, menu_key),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
