CREATE TABLE content_search_documents (
  content_id UUID NOT NULL,
  scope VARCHAR(6) NOT NULL,
  revision BIGINT NOT NULL,
  publication_generation BIGINT NOT NULL,
  terms_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(terms_digest)=32),
  PRIMARY KEY(content_id,scope),
  CONSTRAINT content_search_documents_scope_check CHECK ((scope='draft' AND publication_generation=0) OR (scope='public' AND publication_generation>0)),
  FOREIGN KEY(content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE
);
