CREATE TABLE download_audit (
site_id BINARY(16) NOT NULL,
audit_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
grant_id BINARY(16),
event_name VARCHAR(24) NOT NULL,
range_requested BOOLEAN NOT NULL,
status_code INTEGER,
bytes_written BIGINT,
occurred_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,audit_id),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
FOREIGN KEY (site_id,grant_id) REFERENCES download_grants(site_id,grant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
