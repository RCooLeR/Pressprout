CREATE TABLE download_grants (
site_id BINARY(16) NOT NULL,
grant_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
generation BIGINT NOT NULL CHECK (generation>0),
request_digest CHAR(64) NOT NULL,
token_digest CHAR(64) NOT NULL,
expires_at DATETIME(6) NOT NULL,
revoked BOOLEAN NOT NULL,
PRIMARY KEY (site_id,grant_id),
UNIQUE (site_id,package_id,request_digest),
FOREIGN KEY (site_id,package_id,version_id) REFERENCES download_package_files(site_id,package_id,version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
