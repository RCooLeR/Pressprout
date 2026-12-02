DO $$
BEGIN
 LOCK TABLE content_purges IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM content_purges WHERE source_kind IS NOT NULL) THEN RAISE EXCEPTION 'retained repository content tombstones require a verified pre-update backup'; END IF;
 ALTER TABLE content_purges DROP CONSTRAINT content_purge_repository_source, DROP CONSTRAINT content_purge_repository_identity, DROP COLUMN source_kind, DROP COLUMN source_id, DROP COLUMN source_content_id, DROP COLUMN source_revision;
END $$;
