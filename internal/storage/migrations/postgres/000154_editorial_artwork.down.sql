DO $$
BEGIN
  LOCK TABLE editorial_mcp_connections IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM editorial_mcp_connections WHERE share_artwork OR artwork_decision<>'') THEN
    RAISE EXCEPTION 'retained editorial artwork connections require a verified pre-update backup';
  END IF;
  ALTER TABLE editorial_mcp_connections
    DROP CONSTRAINT editorial_mcp_scope,
    DROP CONSTRAINT editorial_mcp_artwork_decision,
    DROP COLUMN share_artwork,
    DROP COLUMN artwork_decision,
    ADD CHECK (share_text OR share_seo OR share_media);
END $$;
