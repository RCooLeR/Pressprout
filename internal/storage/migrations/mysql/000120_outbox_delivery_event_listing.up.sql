ALTER TABLE outbox_deliveries ADD INDEX outbox_deliveries_event_listing(event_id,site_id,consumer), ALGORITHM=INPLACE, LOCK=NONE;
