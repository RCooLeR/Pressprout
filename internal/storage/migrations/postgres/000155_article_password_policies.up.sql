CREATE TABLE article_password_policies (
  site_id UUID NOT NULL,
  content_id UUID NOT NULL,
  host_id UUID NOT NULL,
  canonical_path VARCHAR(512) COLLATE "C" NOT NULL CHECK (octet_length(canonical_path) BETWEEN 1 AND 512),
  revision BIGINT NOT NULL CHECK (revision > 0),
  publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
  verifier VARCHAR(255) NOT NULL CHECK (octet_length(verifier) BETWEEN 1 AND 255),
  signing_key BYTEA NOT NULL CHECK (octet_length(signing_key)=32),
  PRIMARY KEY (site_id,content_id),
  FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE
);
