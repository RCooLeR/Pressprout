ALTER TABLE discussion_policies ADD COLUMN version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
  ADD COLUMN editorial_override BOOLEAN NOT NULL DEFAULT FALSE;
