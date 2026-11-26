CREATE TABLE publication_event_journal (
site_id UUID NOT NULL,
event_id UUID NOT NULL,
recorded_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,event_id),
FOREIGN KEY (site_id,event_id) REFERENCES outbox(site_id,event_id)
);
