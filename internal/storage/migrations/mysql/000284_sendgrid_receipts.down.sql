-- require_no_sendgrid_receipts
ALTER TABLE mail_attempts DROP CONSTRAINT mail_attempt_receipt_pair, ADD CONSTRAINT mail_attempt_receipt_pair CHECK ((provider IS NULL AND provider_receipt IS NULL) OR (provider IS NOT NULL AND provider IN ('ses','postmark','mailgun') AND provider_receipt IS NOT NULL AND provider_receipt<>'' AND outcome='accepted'));
