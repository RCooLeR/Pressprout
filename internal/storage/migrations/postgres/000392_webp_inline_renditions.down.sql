DO $$
BEGIN
    LOCK TABLE public_inline_media IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM public_inline_media WHERE media_type='image/webp') THEN
        RAISE EXCEPTION 'withdraw WebP inline renditions before downgrading';
    END IF;
    ALTER TABLE public_inline_media DROP CONSTRAINT public_inline_media_media_type_check,
        ADD CONSTRAINT public_inline_media_media_type_check CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
END $$;
