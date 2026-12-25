ALTER TABLE public_featured_media DROP CONSTRAINT public_featured_media_media_type_check,
    ADD CONSTRAINT public_featured_media_media_type_check CHECK (media_type IN ('image/jpeg', 'image/webp', 'image/svg+xml'));
