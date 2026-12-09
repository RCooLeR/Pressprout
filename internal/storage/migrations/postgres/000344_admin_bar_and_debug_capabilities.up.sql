-- Bit 16384 is admin_bar (view public frontend admin bar); bit 32768 is debug_bar
-- (enable per-user in-page debug bar and inspect request traces and error/warning logs).
-- Neither is an OAuth area scope or personal key capability.
ALTER TABLE site_roles
 DROP CONSTRAINT site_roles_area_capabilities,
 ALTER COLUMN capabilities TYPE INTEGER,
 ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 65535);
