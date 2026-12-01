-- require_no_postmark_attempt_bindings
ALTER TABLE mail_attempts DROP CONSTRAINT postmark_attempt_binding, DROP COLUMN postmark_recipient_digest, DROP COLUMN postmark_stream, DROP COLUMN postmark_server_id, DROP COLUMN postmark_generation;
