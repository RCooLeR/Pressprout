CREATE TABLE mail_worker_reports (
site_id BINARY(16) NOT NULL,
worker_id BINARY(16) NOT NULL,
started_at DATETIME(6) NOT NULL,
reported_at DATETIME(6) NOT NULL,
transport TEXT NOT NULL CHECK (OCTET_LENGTH(transport) BETWEEN 2 AND 16384),
PRIMARY KEY (site_id,worker_id),
KEY mail_worker_reports_recent (site_id,reported_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
