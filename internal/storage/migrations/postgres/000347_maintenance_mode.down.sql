ALTER TABLE site_operational_settings
    DROP COLUMN IF EXISTS maintenance_message,
    DROP COLUMN IF EXISTS maintenance_mode;
