ALTER TABLE revision_reference_uses ADD COLUMN target_revision BIGINT NOT NULL DEFAULT 0 CHECK (target_revision>=0);
