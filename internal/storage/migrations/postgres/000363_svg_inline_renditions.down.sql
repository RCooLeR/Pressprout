DO $$
BEGIN
    LOCK TABLE public_inline_media IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM public_inline_media WHERE media_type<>'image/jpeg') THEN
        RAISE EXCEPTION 'withdraw SVG inline renditions before downgrading';
    END IF;
    ALTER TABLE public_inline_media DROP COLUMN media_type;
END $$;
