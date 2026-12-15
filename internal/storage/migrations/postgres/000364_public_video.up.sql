-- The operator's permission to play one original MP4 on public pages, with the picture size and
-- length its own headers declare.
CREATE TABLE public_video_media (
    site_id UUID NOT NULL,
    version_id UUID NOT NULL,
    width INT NOT NULL CHECK (width > 0),
    height INT NOT NULL CHECK (height > 0),
    duration_ms BIGINT NOT NULL CHECK (duration_ms > 0),
    PRIMARY KEY (site_id, version_id),
    FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id)
);
