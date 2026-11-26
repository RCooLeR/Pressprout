CREATE TABLE content_items (
content_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
type_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
translation_group_id UUID NOT NULL,
owner_id UUID NOT NULL,
draft_revision BIGINT NOT NULL DEFAULT 0 CHECK (draft_revision >= 0),
concurrency_version BIGINT NOT NULL DEFAULT 1 CHECK (concurrency_version > 0),
publication_generation BIGINT NOT NULL DEFAULT 0 CHECK (publication_generation >= 0),
UNIQUE (content_id, type_id),
UNIQUE (content_id, site_id, type_id, locale),
UNIQUE (content_id, site_id),
UNIQUE (site_id, translation_group_id, locale),
FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id),
FOREIGN KEY (translation_group_id, site_id, type_id) REFERENCES translation_groups(translation_group_id, site_id, type_id)
);

