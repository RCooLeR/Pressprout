CREATE TABLE mail_worker_reports (
site_id UUID NOT NULL,
worker_id UUID NOT NULL,
started_at TIMESTAMPTZ NOT NULL,
reported_at TIMESTAMPTZ NOT NULL,
transport TEXT NOT NULL CHECK (octet_length(transport) BETWEEN 2 AND 16384),
PRIMARY KEY (site_id,worker_id)
);
CREATE INDEX mail_worker_reports_recent ON mail_worker_reports(site_id,reported_at);
