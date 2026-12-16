DO $$
BEGIN
    LOCK TABLE outbound_webhooks IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM outbound_webhooks WHERE secret_hmac LIKE 'enc:v1:%' OR CHAR_LENGTH(secret_hmac)>128) THEN
        RAISE EXCEPTION 'sealed webhooks require a verified pre-update backup';
    END IF;
    ALTER TABLE outbound_webhooks ALTER COLUMN secret_hmac TYPE VARCHAR(128);
END $$;
