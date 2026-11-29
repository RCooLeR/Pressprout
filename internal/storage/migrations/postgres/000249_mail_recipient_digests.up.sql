ALTER TABLE mail_intents ADD COLUMN recipient_digest CHAR(64) COLLATE "C" CHECK (recipient_digest<>'');
CREATE INDEX mail_intents_recipient ON mail_intents(site_id,recipient_digest,mail_id);
