CREATE TABLE outbox_deliveries (
site_id BINARY(16) NOT NULL,
event_id BINARY(16) NOT NULL,
consumer VARBINARY(64) NOT NULL,
state VARCHAR(9) NOT NULL CHECK (state IN ('ready','leased','completed','failed')),
attempts INTEGER NOT NULL CHECK (attempts>=0),
available_at DATETIME(6) NOT NULL,
lease_owner BINARY(16),
lease_token BINARY(16),
failure_reason VARCHAR(32) NOT NULL,
PRIMARY KEY (site_id,consumer,event_id),
FOREIGN KEY (site_id,event_id) REFERENCES outbox(site_id,event_id),
CHECK ((state='leased' AND lease_owner IS NOT NULL AND lease_token IS NOT NULL)
    OR (state<>'leased' AND lease_owner IS NULL AND lease_token IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
