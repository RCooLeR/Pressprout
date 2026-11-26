-- replace_editorial_mcp_scope
ALTER TABLE editorial_mcp_connections
  {{drop_scope_check}},
  ADD COLUMN share_artwork BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN artwork_decision VARCHAR(9) NOT NULL DEFAULT '',
  ADD CONSTRAINT editorial_mcp_scope CHECK (share_text OR share_seo OR share_media OR share_artwork),
  ADD CONSTRAINT editorial_mcp_artwork_decision CHECK
    (artwork_decision='' OR (share_artwork AND proposal IS NOT NULL AND artwork_decision IN ('approved','dismissed')));
