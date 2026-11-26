CREATE TABLE site_user_grant_changes (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version > 1),
actor_id BINARY(16) NOT NULL,
changed_at DATETIME(6) NOT NULL,
before_role VARCHAR(48) NOT NULL,
before_locale VARBINARY(64) NOT NULL,
before_object_id BINARY(16),
after_role VARCHAR(48) NOT NULL,
after_locale VARBINARY(64) NOT NULL,
after_object_id BINARY(16),
PRIMARY KEY (site_id,user_id,version),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
