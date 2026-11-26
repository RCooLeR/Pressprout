CREATE TABLE content_syndication_updates (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
source_generation BIGINT NOT NULL CHECK (source_generation>0),
source_revision BIGINT NOT NULL CHECK (source_revision>=0),
kind VARCHAR(10) NOT NULL,
state VARCHAR(16) NOT NULL,
payload LONGTEXT NOT NULL,
fingerprint VARCHAR(64) NOT NULL,
decision_fingerprint VARCHAR(64),
submitted_by BINARY(16) NOT NULL,
decided_by BINARY(16),
receipt LONGTEXT,
PRIMARY KEY (site_id,content_id,source_generation),
FOREIGN KEY (site_id,content_id) REFERENCES content_syndication_subscriptions(site_id,content_id),
FOREIGN KEY (site_id,submitted_by) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,decided_by) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

