CREATE TABLE mail_reconciliations (
site_id BINARY(16) NOT NULL,
mail_id BINARY(16) NOT NULL,
decision_id BINARY(16) NOT NULL,
attempt INTEGER NOT NULL CHECK (attempt>=0),
actor_id BINARY(16),
resolution VARCHAR(8) NOT NULL CHECK (resolution IN ('accepted','failed','resend')),
decided_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,mail_id,decision_id),
FOREIGN KEY (site_id,mail_id) REFERENCES mail_intents(site_id,mail_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
