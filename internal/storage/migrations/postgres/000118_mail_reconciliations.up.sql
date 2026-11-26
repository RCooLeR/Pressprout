CREATE TABLE mail_reconciliations (
site_id UUID NOT NULL,
mail_id UUID NOT NULL,
decision_id UUID NOT NULL,
attempt INTEGER NOT NULL CHECK (attempt>=0),
actor_id UUID,
resolution VARCHAR(8) NOT NULL CHECK (resolution IN ('accepted','failed','resend')),
decided_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,mail_id,decision_id),
FOREIGN KEY (site_id,mail_id) REFERENCES mail_intents(site_id,mail_id)
);
