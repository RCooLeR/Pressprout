-- Deleting an article permanently from Trash removes it and every row that
-- names it. This record keeps only that it existed and who removed it:
-- identity, type, language, provenance, counts and times, never a title,
-- slug, body or field value.
CREATE TABLE content_purges (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
type_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
translation_group_id UUID NOT NULL,
owner_id UUID NOT NULL,
actor_id UUID NOT NULL,
revisions BIGINT NOT NULL CHECK (revisions >= 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation >= 0),
audit_entries BIGINT NOT NULL CHECK (audit_entries >= 0),
first_revision_at TIMESTAMPTZ,
wordpress_source_key VARCHAR(128) COLLATE "C",
wordpress_external_id BIGINT CHECK (wordpress_external_id > 0),
purged_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,content_id)
);
CREATE INDEX content_purges_site_time_idx ON content_purges(site_id,purged_at,content_id);
