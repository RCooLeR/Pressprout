DO $$
BEGIN
    LOCK TABLE public_featured_media IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM public_featured_media WHERE media_type<>'image/jpeg') THEN
        RAISE EXCEPTION 'withdraw SVG cover renditions before downgrading';
    END IF;
    ALTER TABLE public_featured_media DROP COLUMN media_type;
END $$;
