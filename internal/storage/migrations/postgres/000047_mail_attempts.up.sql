CREATE TABLE mail_attempts (
site_id UUID NOT NULL,
mail_id UUID NOT NULL,
attempt INTEGER NOT NULL CHECK (attempt>0),
started_at TIMESTAMPTZ NOT NULL,
finished_at TIMESTAMPTZ,
outcome VARCHAR(10) NOT NULL,
outcome_code VARCHAR(32) NOT NULL,
PRIMARY KEY (site_id,mail_id,attempt),
FOREIGN KEY (site_id,mail_id) REFERENCES mail_intents(site_id,mail_id)
);
