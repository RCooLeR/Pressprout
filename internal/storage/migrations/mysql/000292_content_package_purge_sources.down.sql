-- require_no_repository_content_purges
ALTER TABLE content_purges DROP CHECK content_purge_repository_source, DROP INDEX content_purge_repository_identity, DROP COLUMN source_kind, DROP COLUMN source_id, DROP COLUMN source_content_id, DROP COLUMN source_revision;
