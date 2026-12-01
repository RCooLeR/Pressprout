DO $$ BEGIN
LOCK TABLE mail_attempts IN ACCESS EXCLUSIVE MODE;
IF EXISTS (SELECT 1 FROM mail_attempts WHERE postmark_generation IS NOT NULL) THEN RAISE EXCEPTION 'retained Postmark attempt bindings require a verified pre-update backup'; END IF;
ALTER TABLE mail_attempts DROP CONSTRAINT postmark_attempt_binding, DROP COLUMN postmark_recipient_digest, DROP COLUMN postmark_stream, DROP COLUMN postmark_server_id, DROP COLUMN postmark_generation;
END $$;
