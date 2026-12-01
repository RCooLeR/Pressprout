ALTER TABLE mail_attempts
  ADD COLUMN provider VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NULL,
  ADD COLUMN provider_receipt VARCHAR(256) CHARACTER SET ascii COLLATE ascii_bin NULL,
  ADD CONSTRAINT mail_attempt_receipt_pair CHECK (
    (provider IS NULL AND provider_receipt IS NULL) OR
    (provider IS NOT NULL AND provider IN ('ses','postmark') AND provider_receipt IS NOT NULL AND provider_receipt<>'' AND outcome='accepted')
  );
