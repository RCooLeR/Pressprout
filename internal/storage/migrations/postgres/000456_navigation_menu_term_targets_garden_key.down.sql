DO $$
BEGIN
    LOCK TABLE navigation_menu_term_targets IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM navigation_menu_term_targets WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden navigation menu term targets before downgrading';
    END IF;
    ALTER TABLE navigation_menu_term_targets
        DROP CONSTRAINT navigation_menu_term_targets_garden_menu_fkey,
        DROP CONSTRAINT navigation_menu_term_targets_garden_unique,
        DROP CONSTRAINT navigation_menu_term_targets_pkey,
        ADD CONSTRAINT navigation_menu_term_targets_pkey PRIMARY KEY (site_id, term_id, locale, menu_key),
        ADD CONSTRAINT navigation_menu_term_targets_site_id_locale_menu_key_term_i_key UNIQUE (site_id, locale, menu_key, term_id),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
