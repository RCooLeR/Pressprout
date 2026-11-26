CREATE TABLE audit_entries (
audit_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
content_id UUID NOT NULL,
actor_id UUID NOT NULL,
action VARCHAR(64) NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
created_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);

