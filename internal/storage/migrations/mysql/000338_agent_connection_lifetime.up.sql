-- How long an agent connection lives after approval, refreshes included: one hour to 30 days,
-- eight hours until an operator changes it.
ALTER TABLE agent_settings ADD COLUMN connection_lifetime_hours INT NOT NULL DEFAULT 8 CHECK (connection_lifetime_hours BETWEEN 1 AND 720) AFTER client_domains;
