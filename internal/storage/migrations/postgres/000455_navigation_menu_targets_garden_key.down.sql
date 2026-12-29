DO $$
BEGIN
    LOCK TABLE navigation_menu_targets IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM navigation_menu_targets WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden navigation menu targets before downgrading';
    END IF;
    ALTER TABLE navigation_menu_targets
        DROP CONSTRAINT navigation_menu_targets_garden_menu_fkey,
        DROP CONSTRAINT navigation_menu_targets_garden_unique,
        DROP CONSTRAINT navigation_menu_targets_pkey,
        ADD CONSTRAINT navigation_menu_targets_pkey PRIMARY KEY (site_id, content_id, locale, menu_key),
        ADD CONSTRAINT navigation_menu_targets_site_id_locale_menu_key_content_id_key UNIQUE (site_id, locale, menu_key, content_id),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
