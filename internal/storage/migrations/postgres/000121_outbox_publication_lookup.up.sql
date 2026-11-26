CREATE INDEX CONCURRENTLY outbox_publication_lookup ON outbox(content_id,publication_generation)
WHERE event_name='content.published' AND event_version=1;
