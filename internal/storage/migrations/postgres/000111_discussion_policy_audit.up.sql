CREATE TABLE discussion_policy_audit (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
actor_id UUID NOT NULL,
previous_comments_open BOOLEAN NOT NULL,
comments_open BOOLEAN NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, content_id, version),
FOREIGN KEY (site_id, content_id) REFERENCES discussion_policies(site_id, content_id)
);
