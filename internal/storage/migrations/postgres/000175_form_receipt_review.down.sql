DO $$
BEGIN
    LOCK TABLE form_submissions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM form_submissions WHERE submission_locale<>'' OR promoted_content_id IS NOT NULL)
    THEN
        RAISE EXCEPTION 'retained contribution receipt review data requires a verified pre-update backup';
    END IF;
    ALTER TABLE form_submissions
        DROP COLUMN promoted_content_id,
        DROP COLUMN submission_locale;
END $$;
