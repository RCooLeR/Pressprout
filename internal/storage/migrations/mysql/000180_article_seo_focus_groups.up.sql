ALTER TABLE article_seo_focus ADD COLUMN related JSON NULL CHECK (
    related IS NULL OR (JSON_TYPE(related)='ARRAY' AND JSON_LENGTH(related) BETWEEN 1 AND 32));
