CREATE TABLE article_redirect_removals (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
normalized_path VARCHAR(512) COLLATE "C" CHECK (octet_length(normalized_path) <= 512) NOT NULL,
PRIMARY KEY (site_id,host_id,normalized_path)
);
