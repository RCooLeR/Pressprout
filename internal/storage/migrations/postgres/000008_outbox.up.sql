CREATE TABLE outbox (
event_id UUID PRIMARY KEY,
event_name VARCHAR(128) NOT NULL,
event_version BIGINT NOT NULL CHECK (event_version > 0),
site_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
payload JSONB NOT NULL,
created_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);

