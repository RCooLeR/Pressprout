CREATE TABLE editorial_campaigns (
site_id UUID NOT NULL,
campaign_id UUID NOT NULL,
host_id UUID NOT NULL,
proposer_id UUID NOT NULL,
title VARCHAR(255) NOT NULL,
fingerprint VARCHAR(64) NOT NULL,
proposed_at TIMESTAMPTZ NOT NULL,
publisher_id UUID,
authorized_at TIMESTAMPTZ,
receipt TEXT,
PRIMARY KEY (site_id,campaign_id),
FOREIGN KEY (site_id,proposer_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,publisher_id) REFERENCES site_users(site_id,user_id),
CHECK ((publisher_id IS NULL AND authorized_at IS NULL AND receipt IS NULL) OR
       (publisher_id IS NOT NULL AND authorized_at IS NOT NULL AND receipt IS NOT NULL))
);
