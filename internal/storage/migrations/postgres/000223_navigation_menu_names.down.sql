DO $$
BEGIN
  LOCK TABLE navigation_menus, navigation_menu_audit IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM navigation_menus WHERE name<>'') THEN
    RAISE EXCEPTION 'retained navigation menu names require a verified pre-update backup';
  END IF;
  -- An earlier release would reuse the audit versions of a deleted menu's key.
  IF EXISTS (SELECT 1 FROM navigation_menu_audit a WHERE a.definition='null'::jsonb AND NOT EXISTS (
      SELECT 1 FROM navigation_menus m WHERE m.site_id=a.site_id AND m.locale=a.locale AND m.menu_key=a.menu_key)) THEN
    RAISE EXCEPTION 'deleted navigation menus require a verified pre-update backup';
  END IF;
  ALTER TABLE navigation_menus DROP COLUMN name;
END $$;
