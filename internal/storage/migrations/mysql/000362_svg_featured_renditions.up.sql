-- The format of an approved cover rendition: a re-encoded JPEG or a sanitized SVG.
ALTER TABLE public_featured_media ADD COLUMN media_type VARCHAR(32) NOT NULL DEFAULT 'image/jpeg' CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
