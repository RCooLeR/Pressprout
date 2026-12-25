ALTER TABLE site_operational_settings
    ADD COLUMN public_content_security_policy VARCHAR(4096) NOT NULL DEFAULT '';
