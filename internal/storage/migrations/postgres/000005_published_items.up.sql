CREATE TABLE published_items (
content_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
type_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
title VARCHAR(1024) NOT NULL,
host_id UUID NOT NULL,
canonical_path VARCHAR(512) COLLATE "C" CHECK (octet_length(canonical_path) <= 512) NOT NULL,
visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('public','private')),
published_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
FOREIGN KEY (content_id, site_id, type_id, locale) REFERENCES content_items(content_id, site_id, type_id, locale)
);

