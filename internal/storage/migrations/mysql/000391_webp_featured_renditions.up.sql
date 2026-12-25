ALTER TABLE public_featured_media DROP CHECK public_featured_media_chk_4,
    ADD CONSTRAINT public_featured_media_media_type CHECK (media_type IN ('image/jpeg', 'image/webp', 'image/svg+xml'));
