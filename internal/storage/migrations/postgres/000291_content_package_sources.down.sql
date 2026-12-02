DO $$
BEGIN
 LOCK TABLE content_promotion_links IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM content_promotion_links WHERE source_kind<>'site') THEN RAISE EXCEPTION 'retained repository content links require a verified pre-update backup'; END IF;
 ALTER TABLE content_promotion_links DROP CONSTRAINT content_promotion_source_kind, DROP CONSTRAINT content_promotion_links_pkey, DROP COLUMN source_kind, ADD PRIMARY KEY(site_id,source_site_id,source_content_id);
END $$;
