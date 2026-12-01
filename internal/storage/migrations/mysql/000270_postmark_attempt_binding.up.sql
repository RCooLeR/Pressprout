ALTER TABLE mail_attempts
 ADD COLUMN postmark_generation BIGINT NULL,
 ADD COLUMN postmark_server_id BIGINT NULL,
 ADD COLUMN postmark_stream VARCHAR(80) CHARACTER SET ascii COLLATE ascii_bin NULL,
 ADD COLUMN postmark_recipient_digest CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL,
 ADD CONSTRAINT postmark_attempt_binding CHECK (
  (postmark_generation IS NULL AND postmark_server_id IS NULL AND postmark_stream IS NULL AND postmark_recipient_digest IS NULL) OR
  (postmark_generation IS NOT NULL AND postmark_generation>0 AND postmark_server_id IS NOT NULL AND postmark_server_id>0 AND postmark_stream IS NOT NULL AND postmark_stream<>'' AND postmark_recipient_digest IS NOT NULL AND postmark_recipient_digest<>'')
 );
