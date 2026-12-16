-- require_no_review_reassignments
ALTER TABLE editorial_reviews
 DROP CHECK editorial_reviews_chk_6,
 ADD CONSTRAINT editorial_reviews_chk_6 CHECK (
  (state = 'pending' AND version = 1 AND decided_by IS NULL AND decided_at IS NULL AND decision_note = '')
  OR (state IN ('approved','changes_requested') AND version = 2 AND decided_by IS NOT NULL AND decided_at IS NOT NULL)
 );
