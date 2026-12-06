CREATE TABLE editing_locks (
 content_id BINARY(16) NOT NULL,
 lock_path VARCHAR(80) NOT NULL,
 site_id BINARY(16) NOT NULL,
 presence_id BINARY(16) NOT NULL,
 actor_id BINARY(16) NOT NULL,
 taken_from BINARY(16),
 expires_at DATETIME(6) NOT NULL,
 PRIMARY KEY(content_id,lock_path),
 KEY editing_locks_presence(presence_id),
 CONSTRAINT editing_locks_item FOREIGN KEY(content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE,
 CONSTRAINT editing_locks_holder FOREIGN KEY(presence_id) REFERENCES editing_presence(presence_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
