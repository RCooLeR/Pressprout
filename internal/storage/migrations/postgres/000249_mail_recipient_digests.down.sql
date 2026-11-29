DO $$
BEGIN
  LOCK TABLE mail_intents IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_intents WHERE recipient_digest IS NOT NULL OR (state='failed' AND message_body<>'')) THEN
    RAISE EXCEPTION 'retained mail recipient digests and failed messages require a verified pre-update backup';
  END IF;
  DROP INDEX mail_intents_recipient;
  ALTER TABLE mail_intents DROP COLUMN recipient_digest;
END $$;
