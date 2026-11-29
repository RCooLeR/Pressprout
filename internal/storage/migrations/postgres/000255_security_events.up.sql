CREATE TABLE security_events (
site_id UUID NOT NULL,
event_id UUID NOT NULL,
kind VARCHAR(16) COLLATE "C" NOT NULL CHECK (kind IN ('ip_blocked','rate_limited','locked_out')),
address VARCHAR(45) COLLATE "C" NOT NULL CHECK (address<>''),
scope VARCHAR(64) COLLATE "C" NOT NULL,
attempts INTEGER NOT NULL CHECK (attempts>0),
first_at TIMESTAMPTZ NOT NULL,
last_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,event_id),
CHECK (last_at>=first_at)
);
CREATE INDEX security_events_recent ON security_events(site_id,last_at);
CREATE INDEX security_events_address ON security_events(site_id,address,last_at);
