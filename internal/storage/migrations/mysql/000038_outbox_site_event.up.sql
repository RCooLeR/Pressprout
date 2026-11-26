CREATE UNIQUE INDEX outbox_site_event ON outbox(site_id,event_id);
