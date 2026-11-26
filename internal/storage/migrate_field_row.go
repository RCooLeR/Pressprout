package storage

const nativeFieldRowGuard = `SELECT EXISTS (
	SELECT 1 FROM article_revisions WHERE CASE WHEN JSON_VALID(body) THEN
		BINARY JSON_UNQUOTE(JSON_EXTRACT(body,'$.format'))=BINARY 'pressprout.blocks'
		AND JSON_CONTAINS_PATH(body,'one','$.field_row_blocks') ELSE FALSE END
) OR EXISTS (
	SELECT 1 FROM content_promotion_links WHERE CASE WHEN JSON_VALID(source_document) THEN
		BINARY JSON_UNQUOTE(JSON_EXTRACT(source_document,'$.body.format'))=BINARY 'pressprout.blocks'
		AND JSON_CONTAINS_PATH(source_document,'one','$.body.field_row_blocks') ELSE FALSE END
) OR EXISTS (
	SELECT 1 FROM content_syndication_updates
	CROSS JOIN JSON_TABLE(CASE WHEN JSON_VALID(payload) THEN payload ELSE '{}' END, '$.package.entries[*]' COLUMNS (
		document_format VARCHAR(40) PATH '$.document.body.format',
		document_marker INT EXISTS PATH '$.document.body.field_row_blocks',
		base_format VARCHAR(40) PATH '$.base.body.format',
		base_marker INT EXISTS PATH '$.base.body.field_row_blocks'
	)) AS entry
	WHERE (BINARY entry.document_format=BINARY 'pressprout.blocks' AND entry.document_marker=1)
		OR (BINARY entry.base_format=BINARY 'pressprout.blocks' AND entry.base_marker=1)
)`
