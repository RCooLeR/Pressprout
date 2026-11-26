INSERT INTO taxonomy_slug_claims(site_id,locale,kind,normalized_slug,term_id)
SELECT l.site_id,l.locale,l.kind,l.normalized_slug,l.term_id FROM taxonomy_localizations l
WHERE NOT EXISTS (
    SELECT 1 FROM taxonomy_slug_claims c
    WHERE c.site_id=l.site_id AND c.locale=l.locale AND c.kind=l.kind
        AND c.normalized_slug=l.normalized_slug AND c.term_id=l.term_id
);
