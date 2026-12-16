-- Prefer the selected public edition (including operator-supplied dates).
-- Hidden native posts may still have a recorded first release in the news ledger.
UPDATE content_items AS c
SET original_published_at = COALESCE(
    (SELECT p.published_at FROM published_items p
     WHERE p.content_id=c.content_id AND p.visibility='public'),
    (SELECT n.first_public_at FROM news_publication_dates n
     WHERE n.site_id=c.site_id AND n.content_id=c.content_id
       AND NOT EXISTS (SELECT 1 FROM wordpress_import_items w WHERE w.content_id=n.content_id))
)
WHERE c.original_published_at IS NULL AND c.publication_generation > 0;
