CREATE TABLE publication_event_journal (
site_id BINARY(16) NOT NULL,
event_id BINARY(16) NOT NULL,
recorded_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,event_id),
FOREIGN KEY (site_id,event_id) REFERENCES outbox(site_id,event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
