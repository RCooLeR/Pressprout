ALTER TABLE public_inline_media DROP CONSTRAINT public_inline_media_media_type_check,
    ADD CONSTRAINT public_inline_media_media_type_check CHECK (media_type IN ('image/jpeg', 'image/webp', 'image/svg+xml'));
