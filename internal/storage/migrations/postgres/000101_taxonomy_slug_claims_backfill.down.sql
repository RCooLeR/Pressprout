DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM taxonomy_slug_claims c
    LEFT JOIN taxonomy_localizations l
      ON l.site_id=c.site_id AND l.locale=c.locale AND l.term_id=c.term_id AND l.normalized_slug=c.normalized_slug
    WHERE l.term_id IS NULL
  ) THEN
    RAISE EXCEPTION 'retained taxonomy aliases require a verified pre-update backup';
  END IF;
  DELETE FROM taxonomy_slug_claims;
END $$;
