CREATE TABLE image_descriptions (
  site_id UUID NOT NULL,
  version_id UUID NOT NULL,
  description TEXT NOT NULL CHECK (octet_length(description)<=1024),
  revision BIGINT NOT NULL CHECK (revision>0),
  PRIMARY KEY (site_id,version_id),
  FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id) ON DELETE CASCADE
);
