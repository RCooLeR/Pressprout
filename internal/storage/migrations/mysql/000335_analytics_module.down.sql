-- require_analytics_module_on
ALTER TABLE analytics_settings ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT TRUE AFTER site_id;
