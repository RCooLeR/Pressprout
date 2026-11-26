CREATE INDEX user_sessions_user_expiry ON user_sessions(site_id, user_id, expires_at);
