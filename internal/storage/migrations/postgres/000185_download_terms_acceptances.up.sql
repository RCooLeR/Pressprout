CREATE TABLE download_terms_acceptances (
site_id UUID NOT NULL,
package_id UUID NOT NULL,
grant_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
accepted_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
PRIMARY KEY (site_id,package_id,version,grant_id),
FOREIGN KEY (site_id,package_id,grant_id) REFERENCES download_grants(site_id,package_id,grant_id),
FOREIGN KEY (site_id,package_id,version) REFERENCES download_package_terms(site_id,package_id,version)
);
