ALTER TABLE form_submissions
    ADD COLUMN submission_locale VARCHAR(35) COLLATE "C" NOT NULL DEFAULT '',
    ADD COLUMN promoted_content_id UUID UNIQUE,
    ADD CONSTRAINT form_receipt_promoted_content_fk FOREIGN KEY (promoted_content_id, site_id) REFERENCES content_items (content_id, site_id);
CREATE INDEX form_receipt_locale_idx ON form_submissions (site_id, submission_locale, form_key, submission_id);
