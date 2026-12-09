ALTER TABLE site_operational_settings
    ADD COLUMN maintenance_mode BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN maintenance_message VARCHAR(500) NOT NULL DEFAULT '';
