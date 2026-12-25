ALTER TABLE taxonomy_localizations
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT taxonomy_localizations_site_id_locale_kind_normalized_slug_key,
    ADD CONSTRAINT taxonomy_localizations_garden_slug_key UNIQUE (site_id, garden_id, locale, kind, normalized_slug);
