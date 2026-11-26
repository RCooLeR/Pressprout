CREATE TABLE editorial_campaign_members (
site_id UUID NOT NULL,
campaign_id UUID NOT NULL,
content_id UUID NOT NULL,
locale VARCHAR(35) NOT NULL,
title VARCHAR(1024) NOT NULL,
intent TEXT NOT NULL,
PRIMARY KEY (site_id,campaign_id,content_id),
FOREIGN KEY (site_id,campaign_id) REFERENCES editorial_campaigns(site_id,campaign_id) ON DELETE CASCADE,
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
);
