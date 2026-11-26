ALTER TABLE form_submissions
    ADD COLUMN submission_locale VARBINARY(35) NOT NULL DEFAULT '',
    ADD COLUMN promoted_content_id BINARY(16) NULL,
    ADD CONSTRAINT form_receipt_promoted_content_unique UNIQUE (promoted_content_id),
    ADD INDEX form_receipt_promoted_site_idx (promoted_content_id, site_id),
    ADD CONSTRAINT form_receipt_promoted_content_fk FOREIGN KEY (promoted_content_id, site_id) REFERENCES content_items (content_id, site_id),
    ADD INDEX form_receipt_locale_idx (site_id, submission_locale, form_key, submission_id);
