CREATE TABLE postmark_event_traces (
site_id BINARY(16) NOT NULL,
generation BIGINT NOT NULL,
trace_digest CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
event_id BINARY(16) NOT NULL,
PRIMARY KEY(site_id,generation,trace_digest),
FOREIGN KEY(site_id,event_id) REFERENCES postmark_events(site_id,event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
