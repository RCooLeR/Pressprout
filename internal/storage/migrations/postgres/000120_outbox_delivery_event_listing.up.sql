CREATE INDEX CONCURRENTLY outbox_deliveries_event_listing ON outbox_deliveries(event_id,site_id,consumer);
