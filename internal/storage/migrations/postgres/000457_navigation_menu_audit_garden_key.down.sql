DO $$
BEGIN
    LOCK TABLE navigation_menu_audit IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM navigation_menu_audit WHERE garden_id <> '00000000-0000-0000-0000-000000000000') THEN
        RAISE EXCEPTION 'remove sub-garden navigation menu audit rows before downgrading';
    END IF;
    ALTER TABLE navigation_menu_audit
        DROP CONSTRAINT navigation_menu_audit_pkey,
        ADD CONSTRAINT navigation_menu_audit_pkey PRIMARY KEY (site_id, locale, menu_key, version),
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
