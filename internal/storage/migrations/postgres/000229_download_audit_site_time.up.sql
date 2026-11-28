-- The operator log reads the whole site's audit newest first in a bounded
-- window. Package-filtered reads keep using download_audit_package_time_idx.
CREATE INDEX download_audit_site_time_idx ON download_audit(site_id,occurred_at,audit_id);
