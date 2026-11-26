ALTER TABLE content_search_documents
  ADD COLUMN field_policy_version BIGINT NOT NULL DEFAULT 0 CHECK (field_policy_version>=0),
  ADD COLUMN field_search_text TEXT;
