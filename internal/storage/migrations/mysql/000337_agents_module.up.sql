-- Agent connections follow the agents module; the client host settings stay.
ALTER TABLE agent_settings DROP COLUMN connections_enabled;
