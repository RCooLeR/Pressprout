CREATE TABLE site_user_preferences (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
preference_key VARCHAR(32) COLLATE "C" NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
preferences JSONB NOT NULL,
PRIMARY KEY (site_id,user_id,preference_key),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
);
