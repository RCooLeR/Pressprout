CREATE INDEX content_search_terms_lookup_idx ON content_search_terms(scope,term,content_id);
DELETE FROM storage_upgrades WHERE upgrade_key='search-v1';
