CREATE TABLE content_syndication_subscriptions (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
source_site_id UUID NOT NULL,
source_content_id UUID NOT NULL,
source_locale VARCHAR(35) NOT NULL,
source_public_key VARCHAR(64) NOT NULL,
state VARCHAR(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
latest_generation BIGINT NOT NULL CHECK (latest_generation>0),
accepted_generation BIGINT NOT NULL CHECK (accepted_generation>0),
consented_by UUID NOT NULL,
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (site_id,consented_by) REFERENCES site_users(site_id,user_id)
);

