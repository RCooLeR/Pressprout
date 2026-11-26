CREATE TABLE editorial_campaigns (
site_id BINARY(16) NOT NULL,
campaign_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
proposer_id BINARY(16) NOT NULL,
title VARCHAR(255) NOT NULL,
fingerprint VARCHAR(64) NOT NULL,
proposed_at DATETIME(6) NOT NULL,
publisher_id BINARY(16),
authorized_at DATETIME(6),
receipt LONGTEXT,
PRIMARY KEY (site_id,campaign_id),
FOREIGN KEY (site_id,proposer_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,publisher_id) REFERENCES site_users(site_id,user_id),
CHECK ((publisher_id IS NULL AND authorized_at IS NULL AND receipt IS NULL) OR
       (publisher_id IS NOT NULL AND authorized_at IS NOT NULL AND receipt IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
