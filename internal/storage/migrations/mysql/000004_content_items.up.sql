CREATE TABLE content_items (
content_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
translation_group_id BINARY(16) NOT NULL,
owner_id BINARY(16) NOT NULL,
draft_revision BIGINT NOT NULL DEFAULT 0 CHECK (draft_revision >= 0),
concurrency_version BIGINT NOT NULL DEFAULT 1 CHECK (concurrency_version > 0),
publication_generation BIGINT NOT NULL DEFAULT 0 CHECK (publication_generation >= 0),
UNIQUE (content_id, type_id),
UNIQUE (content_id, site_id, type_id, locale),
UNIQUE (content_id, site_id),
UNIQUE (site_id, translation_group_id, locale),
FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id),
FOREIGN KEY (translation_group_id, site_id, type_id) REFERENCES translation_groups(translation_group_id, site_id, type_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

