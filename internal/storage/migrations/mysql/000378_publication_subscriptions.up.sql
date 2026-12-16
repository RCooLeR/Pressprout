CREATE TABLE publication_subscriptions (
    site_id BINARY(16) NOT NULL,
    content_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    PRIMARY KEY (content_id,site_id,user_id),
    FOREIGN KEY (content_id,site_id) REFERENCES content_items (content_id,site_id) ON DELETE CASCADE
) ENGINE=InnoDB;
