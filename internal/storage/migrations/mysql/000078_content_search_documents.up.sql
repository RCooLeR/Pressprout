CREATE TABLE content_search_documents (
  content_id BINARY(16) NOT NULL,
  scope VARBINARY(6) NOT NULL,
  revision BIGINT NOT NULL,
  publication_generation BIGINT NOT NULL,
  terms_digest BINARY(32) NOT NULL,
  PRIMARY KEY(content_id,scope),
  CONSTRAINT content_search_documents_scope_check CHECK ((scope='draft' AND publication_generation=0) OR (scope='public' AND publication_generation>0)),
  FOREIGN KEY(content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
