-- Extend the content_items foreign key's original supporting index in one statement.
ALTER TABLE outbox ADD INDEX outbox_publication_lookup(content_id,site_id,publication_generation),
DROP INDEX content_id, ALGORITHM=INPLACE, LOCK=NONE;
