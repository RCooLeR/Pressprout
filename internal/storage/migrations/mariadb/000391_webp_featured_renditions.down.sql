-- require_no_webp_featured_renditions
ALTER TABLE public_featured_media MODIFY COLUMN media_type VARCHAR(32) NOT NULL DEFAULT 'image/jpeg' CHECK (media_type IN ('image/jpeg', 'image/svg+xml'));
