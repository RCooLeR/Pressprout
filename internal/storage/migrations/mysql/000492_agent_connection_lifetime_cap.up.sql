ALTER TABLE agent_settings
    DROP CHECK agent_settings_chk_2,
    ADD CONSTRAINT agent_settings_connection_lifetime_chk CHECK (connection_lifetime_hours BETWEEN 1 AND 8760);
