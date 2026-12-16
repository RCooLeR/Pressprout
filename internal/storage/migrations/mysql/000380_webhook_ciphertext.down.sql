-- require_no_sealed_webhooks
ALTER TABLE outbound_webhooks MODIFY COLUMN secret_hmac VARCHAR(128) NOT NULL DEFAULT '';
