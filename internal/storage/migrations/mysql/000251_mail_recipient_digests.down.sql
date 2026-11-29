-- require_no_mail_recipient_digests
ALTER TABLE mail_intents DROP KEY mail_intents_recipient, DROP COLUMN recipient_digest;
