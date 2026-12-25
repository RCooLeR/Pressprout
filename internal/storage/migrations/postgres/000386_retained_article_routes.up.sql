CREATE TABLE retained_article_routes (
    content_id UUID NOT NULL,
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    normalized_path VARCHAR(512) COLLATE pg_catalog."C" NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('canonical', 'redirect')),
    redirect_status INT NOT NULL CHECK (redirect_status IN (301, 302, 307, 308)),
    PRIMARY KEY (content_id, site_id, host_id, normalized_path),
    CONSTRAINT retained_article_routes_normalized_path_check CHECK (octet_length(normalized_path) <= 512),
    FOREIGN KEY (content_id, site_id) REFERENCES content_items (content_id, site_id) ON DELETE CASCADE
);
