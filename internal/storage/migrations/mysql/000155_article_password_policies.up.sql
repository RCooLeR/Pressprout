CREATE TABLE article_password_policies (
  site_id BINARY(16) NOT NULL,
  content_id BINARY(16) NOT NULL,
  host_id BINARY(16) NOT NULL,
  canonical_path VARBINARY(512) NOT NULL CHECK (OCTET_LENGTH(canonical_path)>0),
  revision BIGINT NOT NULL CHECK (revision > 0),
  publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
  verifier VARBINARY(255) NOT NULL CHECK (OCTET_LENGTH(verifier)>0),
  signing_key VARBINARY(32) NOT NULL CHECK (OCTET_LENGTH(signing_key)=32),
  PRIMARY KEY (site_id,content_id),
  FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
