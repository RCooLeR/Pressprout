DO $$
BEGIN
    LOCK TABLE agent_connections IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM agent_connections WHERE revoked_at IS NULL AND expires_at > now() AND expires_at > approved_at + INTERVAL '8 hours') THEN
        RAISE EXCEPTION 'set the agent connection lifetime to eight hours before downgrading';
    END IF;
    ALTER TABLE agent_settings DROP COLUMN connection_lifetime_hours;
END $$;
