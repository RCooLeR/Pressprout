ALTER TABLE mail_intents ADD COLUMN recipient_digest CHAR(64) CHARACTER SET ascii COLLATE ascii_bin CHECK (recipient_digest<>''),
ADD KEY mail_intents_recipient (site_id,recipient_digest,mail_id);
