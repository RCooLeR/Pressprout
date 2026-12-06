-- require_consent_module_off
ALTER TABLE consent_settings ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT FALSE AFTER site_id;
