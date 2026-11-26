CREATE TABLE site_user_grant_changes (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version > 1),
actor_id UUID NOT NULL,
changed_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
before_role VARCHAR(48) NOT NULL,
before_locale VARCHAR(64) NOT NULL,
before_object_id UUID,
after_role VARCHAR(48) NOT NULL,
after_locale VARCHAR(64) NOT NULL,
after_object_id UUID,
PRIMARY KEY (site_id,user_id,version),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id)
);
