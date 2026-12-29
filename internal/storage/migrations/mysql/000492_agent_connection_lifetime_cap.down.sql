-- require_legacy_agent_lifetime_cap
ALTER TABLE agent_settings
    DROP CHECK agent_settings_connection_lifetime_chk,
    ADD CONSTRAINT agent_settings_chk_2 CHECK (connection_lifetime_hours BETWEEN 1 AND 720);
