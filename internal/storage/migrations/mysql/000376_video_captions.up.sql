ALTER TABLE video_companions DROP CHECK video_companions_chk_1,
    ADD CONSTRAINT video_companions_track_kind CHECK (kind IN ('poster', 'subtitles', 'captions'));
