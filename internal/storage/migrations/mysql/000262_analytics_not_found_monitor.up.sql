-- The 404 monitor is a desk setting beside statistics collection (it was the serve flag
-- --not-found-monitor). Like collection it is on until an operator turns it off.
ALTER TABLE analytics_settings ADD COLUMN not_found_monitor BOOLEAN NOT NULL DEFAULT TRUE;
