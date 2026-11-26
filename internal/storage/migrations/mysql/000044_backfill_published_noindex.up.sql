-- Read the selected revision and accept only a native boolean noindex.
UPDATE published_items AS p
JOIN article_revisions AS a ON p.content_id=a.content_id AND p.type_id=a.type_id AND p.revision=a.revision
SET p.noindex=TRUE
WHERE BINARY JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(a.body),a.body,'{}'),'$.format'))='pressprout.blocks'
  AND JSON_TYPE(JSON_EXTRACT(IF(JSON_VALID(a.body),a.body,'{}'),'$.version'))='INTEGER'
  AND JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(a.body),a.body,'{}'),'$.version'))='1'
  AND JSON_TYPE(JSON_EXTRACT(IF(JSON_VALID(a.body),a.body,'{}'),'$.seo.noindex'))='BOOLEAN'
  AND JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(a.body),a.body,'{}'),'$.seo.noindex'))='true';
