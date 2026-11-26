CREATE TABLE download_package_terms (
site_id UUID NOT NULL,
package_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
terms_text TEXT NOT NULL CHECK (OCTET_LENGTH(terms_text)<=16384),
PRIMARY KEY (site_id,package_id,version),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id)
);
