CREATE TABLE publication_subscriptions (
    site_id UUID NOT NULL,
    content_id UUID NOT NULL,
    user_id UUID NOT NULL,
    PRIMARY KEY (content_id,site_id,user_id),
    FOREIGN KEY (content_id,site_id) REFERENCES content_items (content_id,site_id) ON DELETE CASCADE
);
