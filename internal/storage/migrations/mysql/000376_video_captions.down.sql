ALTER TABLE video_companions DROP CHECK video_companions_track_kind,
    ADD CONSTRAINT video_companions_chk_1 CHECK (kind IN ('poster', 'subtitles'));
