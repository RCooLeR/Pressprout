CREATE TABLE site_user_preferences (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
preference_key VARCHAR(32) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
preferences JSON NOT NULL,
PRIMARY KEY (site_id,user_id,preference_key),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
