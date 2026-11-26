CREATE TABLE download_packages (
site_id UUID NOT NULL,
package_id UUID NOT NULL,
label VARCHAR(255) NOT NULL,
content_id UUID,
publication_generation BIGINT,
expires_at TIMESTAMPTZ,
generation BIGINT NOT NULL CHECK (generation>0),
grant_quota BIGINT NOT NULL CHECK (grant_quota>=0),
grants_issued BIGINT NOT NULL CHECK (grants_issued>=0),
revoked BOOLEAN NOT NULL,
PRIMARY KEY (site_id,package_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
CHECK ((content_id IS NULL AND publication_generation IS NULL)
	OR (content_id IS NOT NULL AND publication_generation IS NOT NULL AND publication_generation>0))
);
