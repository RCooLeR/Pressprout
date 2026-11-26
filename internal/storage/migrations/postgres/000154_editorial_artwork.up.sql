DO $$
DECLARE scope_check name;
BEGIN
  SELECT conname INTO STRICT scope_check FROM pg_constraint
    WHERE conrelid='editorial_mcp_connections'::regclass AND contype='c'
      AND pg_get_constraintdef(oid) LIKE '%share_text%share_seo%share_media%';
  EXECUTE format('ALTER TABLE editorial_mcp_connections DROP CONSTRAINT %I', scope_check);
END $$;
ALTER TABLE editorial_mcp_connections
  ADD COLUMN share_artwork BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN artwork_decision VARCHAR(9) NOT NULL DEFAULT '',
  ADD CONSTRAINT editorial_mcp_scope CHECK (share_text OR share_seo OR share_media OR share_artwork),
  ADD CONSTRAINT editorial_mcp_artwork_decision CHECK
    (artwork_decision='' OR (share_artwork AND proposal IS NOT NULL AND artwork_decision IN ('approved','dismissed')));
