-- When the last record naming a content-addressed blob goes away (a deleted
-- media file, a withdrawn rendition), the release time starts the grace
-- period after which `pressprout media prune` may delete the bytes. A blob
-- that is referenced again keeps its row until the next release or prune.
CREATE TABLE private_blob_releases (
checksum CHAR(64) NOT NULL PRIMARY KEY,
released_at DATETIME(6) NOT NULL,
INDEX private_blob_releases_time_idx (released_at,checksum),
CHECK (checksum REGEXP '^[0-9a-f]{64}$')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
