CREATE TABLE image_description_terms (
  site_id BINARY(16) NOT NULL,
  version_id BINARY(16) NOT NULL,
  term VARBINARY(2048) NOT NULL CHECK (OCTET_LENGTH(term)>0),
  PRIMARY KEY (site_id,version_id,term),
  KEY image_description_terms_lookup_idx (site_id,term,version_id),
  FOREIGN KEY (site_id,version_id) REFERENCES image_descriptions(site_id,version_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
