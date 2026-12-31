ALTER TABLE site_user_grant_changes ADD COLUMN actor_source VARCHAR(16) COLLATE "C" NOT NULL DEFAULT 'operator';
