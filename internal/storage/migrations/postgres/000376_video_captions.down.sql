ALTER TABLE video_companions DROP CONSTRAINT video_companions_track_kind,
    ADD CONSTRAINT video_companions_kind_check CHECK (kind IN ('poster', 'subtitles'));
