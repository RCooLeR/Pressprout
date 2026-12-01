CREATE TABLE postmark_event_traces (
site_id UUID NOT NULL,
generation BIGINT NOT NULL,
trace_digest CHAR(64) COLLATE "C" NOT NULL,
event_id UUID NOT NULL,
PRIMARY KEY(site_id,generation,trace_digest),
FOREIGN KEY(site_id,event_id) REFERENCES postmark_events(site_id,event_id)
);
