CREATE TABLE reference_usage_rebuilds (
site_id UUID PRIMARY KEY,
after_content_id UUID,
after_revision BIGINT NOT NULL DEFAULT 0 CHECK (after_revision>=0)
);
