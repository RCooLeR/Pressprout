-- The site switch for agent connections, off until an operator turns it on,
-- and which client ID metadata document hosts may register.
CREATE TABLE agent_settings (
 site_id UUID PRIMARY KEY,
 connections_enabled BOOLEAN NOT NULL,
 any_client BOOLEAN NOT NULL,
 client_domains VARCHAR(2048) NOT NULL,
 settings_version BIGINT NOT NULL CHECK (settings_version > 0 AND settings_version <= 9007199254740991)
);
