ALTER TABLE mail_attempts
  ADD COLUMN provider VARCHAR(8) COLLATE "C",
  ADD COLUMN provider_receipt VARCHAR(256) COLLATE "C",
  ADD CONSTRAINT mail_attempt_receipt_pair CHECK (
    (provider IS NULL AND provider_receipt IS NULL) OR
    (provider IS NOT NULL AND provider IN ('ses','postmark') AND provider_receipt IS NOT NULL AND provider_receipt<>'' AND outcome='accepted')
  );
