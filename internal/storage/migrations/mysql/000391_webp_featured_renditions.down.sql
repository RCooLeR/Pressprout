-- require_no_webp_featured_renditions
ALTER TABLE public_featured_media DROP CHECK public_featured_media_media_type,
    ADD CONSTRAINT public_featured_media_chk_4 CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
