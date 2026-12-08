-- Store bounded request context samples (method, path, user agent) on refused
-- security events so operators can inspect what was blocked.
ALTER TABLE security_events
    ADD COLUMN IF NOT EXISTS sample_method VARCHAR(16) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sample_path VARCHAR(256) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sample_user_agent VARCHAR(256) NOT NULL DEFAULT '';
