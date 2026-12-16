DO $$
BEGIN
 LOCK TABLE editorial_reviews IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM editorial_reviews WHERE version > CASE WHEN state='pending' THEN 1 ELSE 2 END) THEN
  RAISE EXCEPTION 'reassigned reviews require a verified pre-update backup';
 END IF;
ALTER TABLE editorial_reviews
 DROP CONSTRAINT editorial_reviews_check2,
 ADD CONSTRAINT editorial_reviews_check2 CHECK (
  (state = 'pending' AND version = 1 AND decided_by IS NULL AND decided_at IS NULL AND decision_note = '')
  OR (state IN ('approved','changes_requested') AND version = 2 AND decided_by IS NOT NULL AND decided_at IS NOT NULL)
 );
END $$;
