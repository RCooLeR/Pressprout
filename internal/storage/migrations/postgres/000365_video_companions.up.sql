-- The poster image and the subtitle files a video version is shown with. A poster has no
-- language or label; a video has one subtitle file per language.
CREATE TABLE video_companions (
    site_id UUID NOT NULL,
    video_version_id UUID NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('poster', 'subtitles')),
    locale VARCHAR(35) COLLATE pg_catalog."C" NOT NULL,
    version_id UUID NOT NULL,
    label VARCHAR(100) NOT NULL,
    PRIMARY KEY (site_id, video_version_id, kind, locale),
    FOREIGN KEY (site_id, video_version_id) REFERENCES private_file_versions(site_id, version_id) ON DELETE CASCADE,
    FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id)
);
CREATE INDEX video_companions_file_idx ON video_companions (site_id, version_id);
