CREATE TABLE content_search_terms (
  content_id UUID NOT NULL,
  scope VARCHAR(6) NOT NULL,
  term BYTEA NOT NULL CHECK (OCTET_LENGTH(term) BETWEEN 1 AND 256),
  PRIMARY KEY(content_id,scope,term),
  FOREIGN KEY(content_id,scope) REFERENCES content_search_documents(content_id,scope) ON DELETE CASCADE
);
