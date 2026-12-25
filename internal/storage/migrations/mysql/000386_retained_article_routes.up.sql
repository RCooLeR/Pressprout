CREATE TABLE retained_article_routes (
    content_id BINARY(16) NOT NULL,
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    normalized_path VARBINARY(512) NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('canonical', 'redirect')),
    redirect_status INT NOT NULL CHECK (redirect_status IN (301, 302, 307, 308)),
    PRIMARY KEY (content_id, site_id, host_id, normalized_path),
    FOREIGN KEY (content_id, site_id) REFERENCES content_items (content_id, site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
