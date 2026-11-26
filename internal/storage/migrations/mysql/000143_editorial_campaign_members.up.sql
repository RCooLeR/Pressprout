CREATE TABLE editorial_campaign_members (
site_id BINARY(16) NOT NULL,
campaign_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
title VARCHAR(1024) NOT NULL,
intent LONGTEXT NOT NULL,
PRIMARY KEY (site_id,campaign_id,content_id),
FOREIGN KEY (site_id,campaign_id) REFERENCES editorial_campaigns(site_id,campaign_id) ON DELETE CASCADE,
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
