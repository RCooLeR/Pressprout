-- Site statistics follow the analytics module; the 404 monitor switch stays.
ALTER TABLE analytics_settings DROP COLUMN enabled;
