ALTER TABLE article_seo_focus ADD COLUMN related jsonb CHECK (
    related IS NULL OR (jsonb_typeof(related)='array' AND jsonb_array_length(related) BETWEEN 1 AND 32));
