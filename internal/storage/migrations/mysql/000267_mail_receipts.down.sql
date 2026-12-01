-- require_no_mail_provider_receipts
ALTER TABLE mail_attempts DROP CONSTRAINT mail_attempt_receipt_pair, DROP COLUMN provider_receipt, DROP COLUMN provider;
