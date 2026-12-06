CREATE TABLE editing_locks (
 content_id UUID NOT NULL,
 lock_path VARCHAR(80) COLLATE "C" NOT NULL,
 site_id UUID NOT NULL,
 presence_id UUID NOT NULL,
 actor_id UUID NOT NULL,
 taken_from UUID,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(content_id,lock_path),
 FOREIGN KEY(content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE,
 FOREIGN KEY(presence_id) REFERENCES editing_presence(presence_id) ON DELETE CASCADE
);
CREATE INDEX editing_locks_presence ON editing_locks(presence_id);
