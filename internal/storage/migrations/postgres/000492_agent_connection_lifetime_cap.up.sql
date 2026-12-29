ALTER TABLE agent_settings
    DROP CONSTRAINT agent_settings_connection_lifetime_hours_check,
    ADD CONSTRAINT agent_settings_connection_lifetime_hours_check CHECK (connection_lifetime_hours BETWEEN 1 AND 8760);
