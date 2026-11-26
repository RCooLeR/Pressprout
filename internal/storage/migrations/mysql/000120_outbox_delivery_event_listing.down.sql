ALTER TABLE outbox_deliveries DROP INDEX outbox_deliveries_event_listing, ALGORITHM=INPLACE, LOCK=NONE;
