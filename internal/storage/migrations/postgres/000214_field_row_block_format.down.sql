DO $$
BEGIN
  LOCK TABLE article_revisions, content_promotion_links, content_syndication_updates IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (
    SELECT 1 FROM article_revisions
    WHERE CASE WHEN body IS JSON OBJECT THEN
      body::json->>'format' = 'pressprout.blocks' AND body::json->'field_row_blocks' IS NOT NULL
    ELSE FALSE END
  ) OR EXISTS (
    SELECT 1 FROM content_promotion_links
    WHERE CASE WHEN source_document IS JSON OBJECT THEN
      source_document::json #>> '{body,format}' = 'pressprout.blocks'
      AND source_document::json #> '{body,field_row_blocks}' IS NOT NULL
    ELSE FALSE END
  ) OR EXISTS (
    SELECT 1 FROM content_syndication_updates
    CROSS JOIN LATERAL (SELECT CASE WHEN payload IS JSON OBJECT THEN payload::json #> '{package,entries}' END) AS p(entries)
    CROSS JOIN LATERAL json_array_elements(CASE WHEN json_typeof(p.entries) = 'array' THEN p.entries ELSE '[]'::json END) AS e(entry)
    WHERE (e.entry #>> '{document,body,format}' = 'pressprout.blocks'
      AND e.entry #> '{document,body,field_row_blocks}' IS NOT NULL)
      OR (e.entry #>> '{base,body,format}' = 'pressprout.blocks'
      AND e.entry #> '{base,body,field_row_blocks}' IS NOT NULL)
  ) THEN
    RAISE EXCEPTION 'retained native field-row blocks require a verified pre-update backup';
  END IF;
END $$;
