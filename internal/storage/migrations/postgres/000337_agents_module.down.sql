DO $$
BEGIN
    LOCK TABLE module_states IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM module_states WHERE module_id = 'agents' AND enabled) THEN
        RAISE EXCEPTION 'turn the agents module off before downgrading';
    END IF;
    ALTER TABLE agent_settings ADD COLUMN connections_enabled BOOLEAN NOT NULL DEFAULT FALSE;
END $$;
