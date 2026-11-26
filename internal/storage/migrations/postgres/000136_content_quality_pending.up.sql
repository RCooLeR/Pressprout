CREATE TABLE content_quality_pending (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
saved_revision BIGINT NOT NULL CHECK (saved_revision > 0),
saved_version BIGINT NOT NULL CHECK (saved_version > 0),
available_at TIMESTAMPTZ NOT NULL,
attempts INTEGER NOT NULL CHECK (attempts BETWEEN 0 AND 16),
lease_token UUID,
lease_actor UUID,
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
CHECK ((lease_token IS NULL) = (lease_actor IS NULL))
);

CREATE INDEX content_quality_pending_ready ON content_quality_pending(site_id,available_at,content_id);
