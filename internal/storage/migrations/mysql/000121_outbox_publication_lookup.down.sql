ALTER TABLE outbox ADD INDEX content_id(content_id,site_id),
DROP INDEX outbox_publication_lookup, ALGORITHM=INPLACE, LOCK=NONE;
