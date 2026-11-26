CREATE TABLE image_description_terms (
  site_id UUID NOT NULL,
  version_id UUID NOT NULL,
  term BYTEA NOT NULL CHECK (octet_length(term) BETWEEN 1 AND 2048),
  PRIMARY KEY (site_id,version_id,term),
  FOREIGN KEY (site_id,version_id) REFERENCES image_descriptions(site_id,version_id) ON DELETE CASCADE
);
CREATE INDEX image_description_terms_lookup_idx ON image_description_terms(site_id,term,version_id);
