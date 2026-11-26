CREATE TABLE outbox_deliveries (
site_id UUID NOT NULL,
event_id UUID NOT NULL,
consumer VARCHAR(64) COLLATE "C" NOT NULL,
state VARCHAR(9) NOT NULL CHECK (state IN ('ready','leased','completed','failed')),
attempts INTEGER NOT NULL CHECK (attempts>=0),
available_at TIMESTAMPTZ NOT NULL,
lease_owner UUID,
lease_token UUID,
failure_reason VARCHAR(32) NOT NULL,
PRIMARY KEY (site_id,consumer,event_id),
FOREIGN KEY (site_id,event_id) REFERENCES outbox(site_id,event_id),
CHECK ((state='leased' AND lease_owner IS NOT NULL AND lease_token IS NOT NULL)
    OR (state<>'leased' AND lease_owner IS NULL AND lease_token IS NULL))
);
