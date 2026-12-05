DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM article_revisions WHERE agent_name IS NOT NULL) THEN RAISE EXCEPTION 'retained agent attribution requires a verified pre-update backup'; END IF;
 ALTER TABLE article_revisions DROP COLUMN agent_name;
END $$;
