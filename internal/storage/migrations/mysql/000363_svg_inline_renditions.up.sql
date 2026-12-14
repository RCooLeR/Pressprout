-- The format of an approved inline and gallery rendition: a re-encoded JPEG or a sanitized SVG.
ALTER TABLE public_inline_media ADD COLUMN media_type VARCHAR(32) NOT NULL DEFAULT 'image/jpeg' CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
