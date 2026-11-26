CREATE TABLE content_syndication_subscriptions (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
source_site_id BINARY(16) NOT NULL,
source_content_id BINARY(16) NOT NULL,
source_locale VARCHAR(35) NOT NULL,
source_public_key VARCHAR(64) NOT NULL,
state VARCHAR(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
latest_generation BIGINT NOT NULL CHECK (latest_generation>0),
accepted_generation BIGINT NOT NULL CHECK (accepted_generation>0),
consented_by BINARY(16) NOT NULL,
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (site_id,consented_by) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

