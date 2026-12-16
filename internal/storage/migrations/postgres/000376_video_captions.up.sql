ALTER TABLE video_companions DROP CONSTRAINT video_companions_kind_check,
    ADD CONSTRAINT video_companions_track_kind CHECK (kind IN ('poster', 'subtitles', 'captions'));
