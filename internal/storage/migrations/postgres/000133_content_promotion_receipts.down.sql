DO $$
BEGIN
  LOCK TABLE content_promotion_receipts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_promotion_receipts) THEN
    RAISE EXCEPTION 'retained content promotion state requires a verified pre-update backup';
  END IF;
  DROP TABLE content_promotion_receipts;
END $$;

