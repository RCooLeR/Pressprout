CREATE TABLE editorial_mcp_connections (
site_id UUID NOT NULL,
actor_id UUID NOT NULL,
content_id UUID NOT NULL,
connection_id UUID NOT NULL UNIQUE,
token_digest BYTEA NOT NULL CHECK (octet_length(token_digest) = 32),
session_digest BYTEA NOT NULL CHECK (octet_length(session_digest) = 32),
content_version BIGINT NOT NULL CHECK (content_version > 0),
draft_revision BIGINT NOT NULL CHECK (draft_revision > 0),
share_text BOOLEAN NOT NULL,
share_seo BOOLEAN NOT NULL,
share_media BOOLEAN NOT NULL,
expires_at TIMESTAMPTZ NOT NULL,
proposal TEXT,
PRIMARY KEY (site_id,actor_id,content_id),
UNIQUE (site_id,token_digest),
CHECK (share_text OR share_seo OR share_media),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE
);
CREATE INDEX editorial_mcp_expiry ON editorial_mcp_connections (site_id,expires_at,connection_id);
