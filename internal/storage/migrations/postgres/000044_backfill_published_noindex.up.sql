-- Preserve legacy numeric lexemes and skip malformed documents before extraction.
UPDATE published_items AS p
SET noindex=TRUE
FROM article_revisions AS a
CROSS JOIN LATERAL (
  SELECT CASE WHEN a.body IS JSON OBJECT WITH UNIQUE KEYS
    THEN a.body::json ELSE '{}'::json END AS body
) AS parsed
WHERE p.content_id=a.content_id AND p.type_id=a.type_id AND p.revision=a.revision
  AND parsed.body->>'format'='pressprout.blocks'
  AND json_typeof(parsed.body->'version')='number' AND parsed.body->>'version'='1'
  AND json_typeof(parsed.body #> '{seo,noindex}')='boolean' AND parsed.body #>> '{seo,noindex}'='true';
