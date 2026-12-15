DO $$
BEGIN
    LOCK TABLE video_companions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM video_companions) THEN
        RAISE EXCEPTION 'remove video posters and subtitles before downgrading';
    END IF;
    DROP TABLE video_companions;
END $$;
