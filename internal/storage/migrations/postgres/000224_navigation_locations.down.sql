DO $$
BEGIN
  LOCK TABLE navigation_locations IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM navigation_locations) THEN
    RAISE EXCEPTION 'retained navigation menu locations require a verified pre-update backup';
  END IF;
  DROP TABLE navigation_locations;
END $$;
