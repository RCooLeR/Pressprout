CREATE INDEX outbox_deliveries_ready ON outbox_deliveries(site_id,consumer,state,available_at,event_id);
