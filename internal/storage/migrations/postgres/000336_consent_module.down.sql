DO $$
BEGIN
    LOCK TABLE module_states IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM module_states WHERE module_id = 'consent' AND enabled) THEN
        RAISE EXCEPTION 'turn the consent module off before downgrading';
    END IF;
    ALTER TABLE consent_settings ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT FALSE;
END $$;
