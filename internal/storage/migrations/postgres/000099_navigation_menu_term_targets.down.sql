DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM navigation_menu_term_targets) THEN
    RAISE EXCEPTION 'term-linked navigation menus require a verified pre-update backup';
  END IF;
  DROP TABLE navigation_menu_term_targets;
END $$;
