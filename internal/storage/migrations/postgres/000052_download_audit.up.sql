CREATE TABLE download_audit (
site_id UUID NOT NULL,
audit_id UUID NOT NULL,
package_id UUID NOT NULL,
grant_id UUID,
event_name VARCHAR(24) NOT NULL,
range_requested BOOLEAN NOT NULL,
status_code INTEGER,
bytes_written BIGINT,
occurred_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,audit_id),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
FOREIGN KEY (site_id,grant_id) REFERENCES download_grants(site_id,grant_id)
);
