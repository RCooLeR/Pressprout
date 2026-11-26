-- require_no_editorial_mcp_artwork
ALTER TABLE editorial_mcp_connections
  {{drop_scope_check}},
  {{drop_decision_check}},
  DROP COLUMN share_artwork,
  DROP COLUMN artwork_decision,
  ADD CHECK (share_text OR share_seo OR share_media);
