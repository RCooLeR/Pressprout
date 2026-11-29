CREATE TABLE security_events (
site_id BINARY(16) NOT NULL,
event_id BINARY(16) NOT NULL,
kind VARCHAR(16) NOT NULL CHECK (kind IN ('ip_blocked','rate_limited','locked_out')),
address VARCHAR(45) NOT NULL CHECK (address<>''),
scope VARCHAR(64) NOT NULL,
attempts INTEGER NOT NULL CHECK (attempts>0),
first_at DATETIME(6) NOT NULL,
last_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,event_id),
KEY security_events_recent (site_id,last_at),
KEY security_events_address (site_id,address,last_at),
CHECK (last_at>=first_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
