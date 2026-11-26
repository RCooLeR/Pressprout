CREATE TABLE content_search_terms (
  content_id BINARY(16) NOT NULL,
  scope VARBINARY(6) NOT NULL,
  term VARBINARY(256) NOT NULL,
  PRIMARY KEY(content_id,scope,term),
  INDEX content_search_terms_lookup_idx (scope,term,content_id),
  CONSTRAINT content_search_term_length_check CHECK (OCTET_LENGTH(term) BETWEEN 1 AND 256),
  FOREIGN KEY(content_id,scope) REFERENCES content_search_documents(content_id,scope) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
