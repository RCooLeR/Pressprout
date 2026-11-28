-- When the last record naming a content-addressed blob goes away (a deleted
-- media file, a withdrawn rendition), the release time starts the grace
-- period after which `pressprout media prune` may delete the bytes. A blob
-- that is referenced again keeps its row until the next release or prune.
CREATE TABLE private_blob_releases (
checksum CHAR(64) COLLATE "C" NOT NULL PRIMARY KEY CHECK (checksum ~ '^[0-9a-f]{64}$'),
released_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX private_blob_releases_time_idx ON private_blob_releases(released_at,checksum);
