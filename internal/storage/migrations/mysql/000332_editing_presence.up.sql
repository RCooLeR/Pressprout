CREATE TABLE editing_presence (
 presence_id BINARY(16) PRIMARY KEY,
 site_id BINARY(16) NOT NULL,
 content_id BINARY(16) NOT NULL,
 actor_id BINARY(16) NOT NULL,
 actor_kind VARCHAR(8) NOT NULL CHECK(actor_kind IN ('desk','key','agent')),
 session_digest BINARY(32),
 credential_id BINARY(16),
 client_label VARCHAR(128),
 focus_path VARCHAR(80),
 saved_revision BIGINT CHECK(saved_revision IS NULL OR saved_revision>0),
 expires_at DATETIME(6) NOT NULL,
 UNIQUE KEY editing_presence_credential(content_id,credential_id),
 KEY editing_presence_content(content_id,expires_at),
 CONSTRAINT editing_presence_item FOREIGN KEY(content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE,
 CONSTRAINT editing_presence_actor FOREIGN KEY(site_id,actor_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
 CHECK((actor_kind='desk' AND session_digest IS NOT NULL AND credential_id IS NULL AND client_label IS NULL AND saved_revision IS NULL)
  OR (actor_kind<>'desk' AND session_digest IS NULL AND credential_id IS NOT NULL AND saved_revision IS NOT NULL AND focus_path IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
