DO $$
BEGIN
    LOCK TABLE public_video_media IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM public_video_media) THEN
        RAISE EXCEPTION 'withdraw public video playback before downgrading';
    END IF;
    DROP TABLE public_video_media;
END $$;
