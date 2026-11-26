CREATE TABLE reading_posts_pages (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
content_id UUID NOT NULL,
PRIMARY KEY (site_id,host_id,locale),
FOREIGN KEY (site_id,host_id) REFERENCES reading_settings(site_id,host_id) ON DELETE CASCADE
);
