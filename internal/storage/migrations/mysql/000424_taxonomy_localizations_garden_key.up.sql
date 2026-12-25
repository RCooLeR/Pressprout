ALTER TABLE taxonomy_localizations
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP INDEX site_id,
    ADD UNIQUE KEY taxonomy_localizations_garden_slug_key (site_id, garden_id, locale, kind, normalized_slug);
