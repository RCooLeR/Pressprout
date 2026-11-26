CREATE TABLE mail_failure_alerts (
    site_id BINARY(16) NOT NULL,
    mail_id BINARY(16) NOT NULL,
    mail_attempt INTEGER NOT NULL CHECK (mail_attempt>=0),
    event_id BINARY(16) NOT NULL,
    outcome VARCHAR(7) NOT NULL CHECK (outcome IN ('failed','unknown')),
    detected_at DATETIME(6) NOT NULL,
    delivery_state VARCHAR(9) NOT NULL CHECK (delivery_state IN ('ready','leased','delivered')),
    delivery_attempts INTEGER NOT NULL CHECK (delivery_attempts>=0),
    available_at DATETIME(6) NOT NULL,
    lease_token BINARY(16),
    PRIMARY KEY (site_id,mail_id,mail_attempt),
    UNIQUE (site_id,event_id),
    FOREIGN KEY (site_id,mail_id) REFERENCES mail_intents(site_id,mail_id),
    CHECK ((delivery_state='leased' AND lease_token IS NOT NULL) OR (delivery_state<>'leased' AND lease_token IS NULL)),
    INDEX mail_failure_alerts_due (site_id,delivery_state,available_at,event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
