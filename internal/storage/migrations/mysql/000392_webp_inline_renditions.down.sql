-- require_no_webp_inline_renditions
ALTER TABLE public_inline_media DROP CHECK public_inline_media_media_type,
    ADD CONSTRAINT public_inline_media_chk_4 CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
