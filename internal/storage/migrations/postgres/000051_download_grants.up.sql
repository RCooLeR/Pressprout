CREATE TABLE download_grants (
site_id UUID NOT NULL,
grant_id UUID NOT NULL,
package_id UUID NOT NULL,
version_id UUID NOT NULL,
generation BIGINT NOT NULL CHECK (generation>0),
request_digest CHAR(64) NOT NULL,
token_digest CHAR(64) NOT NULL,
expires_at TIMESTAMPTZ NOT NULL,
revoked BOOLEAN NOT NULL,
PRIMARY KEY (site_id,grant_id),
UNIQUE (site_id,package_id,request_digest),
FOREIGN KEY (site_id,package_id,version_id) REFERENCES download_package_files(site_id,package_id,version_id)
);
