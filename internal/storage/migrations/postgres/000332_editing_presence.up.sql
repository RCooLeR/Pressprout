CREATE TABLE editing_presence (
 presence_id UUID PRIMARY KEY,
 site_id UUID NOT NULL,
 content_id UUID NOT NULL,
 actor_id UUID NOT NULL,
 actor_kind VARCHAR(8) COLLATE "C" NOT NULL CHECK(actor_kind IN ('desk','key','agent')),
 session_digest BYTEA CHECK(session_digest IS NULL OR OCTET_LENGTH(session_digest)=32),
 credential_id UUID,
 client_label VARCHAR(128),
 focus_path VARCHAR(80) COLLATE "C",
 saved_revision BIGINT CHECK(saved_revision IS NULL OR saved_revision>0),
 expires_at TIMESTAMPTZ NOT NULL,
 UNIQUE(content_id,credential_id),
 FOREIGN KEY(content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE,
 FOREIGN KEY(site_id,actor_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
 CHECK((actor_kind='desk' AND session_digest IS NOT NULL AND credential_id IS NULL AND client_label IS NULL AND saved_revision IS NULL)
  OR (actor_kind<>'desk' AND session_digest IS NULL AND credential_id IS NOT NULL AND saved_revision IS NOT NULL AND focus_path IS NULL))
);
CREATE INDEX editing_presence_content ON editing_presence(content_id,expires_at);
