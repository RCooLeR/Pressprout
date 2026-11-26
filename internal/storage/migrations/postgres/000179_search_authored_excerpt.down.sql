DELETE FROM storage_upgrades WHERE upgrade_key='search-excerpt-v2'
    OR upgrade_key LIKE 'search-excerpt-v2:%'
    OR (upgrade_key='search-v1' AND EXISTS (SELECT 1 FROM content_search_documents WHERE excerpt_indexed));
DELETE FROM content_search_documents WHERE excerpt_indexed;
ALTER TABLE content_search_documents DROP COLUMN excerpt_indexed;
