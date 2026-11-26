CREATE TABLE mail_attempts (
site_id BINARY(16) NOT NULL,
mail_id BINARY(16) NOT NULL,
attempt INTEGER NOT NULL CHECK (attempt>0),
started_at DATETIME(6) NOT NULL,
finished_at DATETIME(6),
outcome VARCHAR(10) NOT NULL,
outcome_code VARCHAR(32) NOT NULL,
PRIMARY KEY (site_id,mail_id,attempt),
FOREIGN KEY (site_id,mail_id) REFERENCES mail_intents(site_id,mail_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
