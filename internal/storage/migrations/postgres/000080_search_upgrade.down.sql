DELETE FROM storage_upgrades WHERE upgrade_key='search-v1';
DROP INDEX content_search_terms_lookup_idx;
