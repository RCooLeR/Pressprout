-- Deleting an article permanently from Trash removes it and every row that
-- names it. This record keeps only that it existed and who removed it:
-- identity, type, language, provenance, counts and times, never a title,
-- slug, body or field value.
CREATE TABLE content_purges (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
translation_group_id BINARY(16) NOT NULL,
owner_id BINARY(16) NOT NULL,
actor_id BINARY(16) NOT NULL,
revisions BIGINT NOT NULL CHECK (revisions >= 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation >= 0),
audit_entries BIGINT NOT NULL CHECK (audit_entries >= 0),
first_revision_at DATETIME(6),
wordpress_source_key VARBINARY(128),
wordpress_external_id BIGINT CHECK (wordpress_external_id > 0),
purged_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,content_id),
INDEX content_purges_site_time_idx (site_id,purged_at,content_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
