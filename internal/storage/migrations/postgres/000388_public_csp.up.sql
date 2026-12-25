ALTER TABLE site_operational_settings
    ADD COLUMN IF NOT EXISTS public_content_security_policy TEXT NOT NULL DEFAULT '';
