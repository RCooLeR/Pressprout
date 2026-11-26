CREATE TABLE revision_reference_uses (
site_id UUID NOT NULL,
target_kind VARCHAR(8) NOT NULL CHECK (target_kind IN ('article','media')),
target_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL,
ordinal INTEGER NOT NULL CHECK (ordinal>=0),
occurrence_path VARCHAR(1450) NOT NULL,
field_key VARCHAR(128) NOT NULL,
PRIMARY KEY (site_id,target_kind,target_id,content_id,revision,ordinal),
UNIQUE (site_id,content_id,revision,ordinal),
FOREIGN KEY (site_id,content_id,revision) REFERENCES revision_usage_sets(site_id,content_id,revision) ON DELETE CASCADE
);
