DO $$
BEGIN
    LOCK TABLE module_states IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM module_states WHERE module_id = 'analytics' AND NOT enabled) THEN
        RAISE EXCEPTION 'turn the analytics module on before downgrading';
    END IF;
    ALTER TABLE analytics_settings ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT TRUE;
END $$;
