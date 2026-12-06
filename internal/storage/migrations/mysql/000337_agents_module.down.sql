-- require_agents_module_off
ALTER TABLE agent_settings ADD COLUMN connections_enabled BOOLEAN NOT NULL DEFAULT FALSE AFTER site_id;
