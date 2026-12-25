-- require_no_subgarden_taxonomy_localizations
ALTER TABLE taxonomy_localizations
    DROP INDEX taxonomy_localizations_garden_slug_key,
    ADD UNIQUE KEY site_id (site_id, locale, kind, normalized_slug),
    MODIFY COLUMN garden_id BINARY(16) NULL;
