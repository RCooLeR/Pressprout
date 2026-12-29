DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM agent_settings WHERE connection_lifetime_hours > 720) THEN
        RAISE EXCEPTION 'reduce agent connection lifetime to 720 hours or less before downgrading';
    END IF;
END $$;
ALTER TABLE agent_settings
    DROP CONSTRAINT agent_settings_connection_lifetime_hours_check,
    ADD CONSTRAINT agent_settings_connection_lifetime_hours_check CHECK (connection_lifetime_hours BETWEEN 1 AND 720);
