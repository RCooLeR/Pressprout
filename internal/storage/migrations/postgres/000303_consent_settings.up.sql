CREATE TABLE consent_settings (
 site_id UUID PRIMARY KEY,
 enabled BOOLEAN NOT NULL,
 notices_json TEXT NOT NULL,
 choice_ttl_days INTEGER NOT NULL CHECK(choice_ttl_days BETWEEN 1 AND 730),
 receipt_retention_days INTEGER NOT NULL CHECK(receipt_retention_days BETWEEN 1 AND 3650),
 services_json TEXT NOT NULL,
 settings_version BIGINT NOT NULL CHECK(settings_version BETWEEN 0 AND 4503599627370494)
);