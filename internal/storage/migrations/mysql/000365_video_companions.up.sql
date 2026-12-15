-- The poster image and the subtitle files a video version is shown with. A poster has no
-- language or label; a video has one subtitle file per language.
CREATE TABLE video_companions (
    site_id BINARY(16) NOT NULL,
    video_version_id BINARY(16) NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('poster', 'subtitles')),
    locale VARCHAR(35) NOT NULL,
    version_id BINARY(16) NOT NULL,
    label VARCHAR(100) NOT NULL,
    PRIMARY KEY (site_id, video_version_id, kind, locale),
    INDEX video_companions_file_idx (site_id, version_id),
    CONSTRAINT fk_video_companions_video FOREIGN KEY (site_id, video_version_id) REFERENCES private_file_versions(site_id, version_id) ON DELETE CASCADE,
    CONSTRAINT fk_video_companions_file FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
