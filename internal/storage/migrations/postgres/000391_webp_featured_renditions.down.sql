DO $$
BEGIN
    LOCK TABLE public_featured_media IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM public_featured_media WHERE media_type='image/webp') THEN
        RAISE EXCEPTION 'withdraw WebP cover renditions before downgrading';
    END IF;
    ALTER TABLE public_featured_media DROP CONSTRAINT public_featured_media_media_type_check,
        ADD CONSTRAINT public_featured_media_media_type_check CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
END $$;
