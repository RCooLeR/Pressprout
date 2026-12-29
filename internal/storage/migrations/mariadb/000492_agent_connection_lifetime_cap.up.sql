ALTER TABLE agent_settings
    MODIFY COLUMN connection_lifetime_hours INT NOT NULL DEFAULT 8 CHECK (connection_lifetime_hours BETWEEN 1 AND 8760);
