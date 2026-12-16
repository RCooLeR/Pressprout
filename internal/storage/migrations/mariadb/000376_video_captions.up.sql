ALTER TABLE video_companions MODIFY COLUMN kind VARCHAR(16) NOT NULL CHECK (kind IN ('poster', 'subtitles', 'captions'));
