CREATE TABLE image_descriptions (
  site_id BINARY(16) NOT NULL,
  version_id BINARY(16) NOT NULL,
  description TEXT NOT NULL CHECK (OCTET_LENGTH(description)<=1024),
  revision BIGINT NOT NULL CHECK (revision>0),
  PRIMARY KEY (site_id,version_id),
  FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
