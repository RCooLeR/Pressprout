-- require_no_form_receipt_review
ALTER TABLE form_submissions
    DROP FOREIGN KEY form_receipt_promoted_content_fk,
    DROP INDEX form_receipt_promoted_site_idx,
    DROP INDEX form_receipt_promoted_content_unique,
    DROP INDEX form_receipt_locale_idx,
    DROP COLUMN promoted_content_id,
    DROP COLUMN submission_locale;
