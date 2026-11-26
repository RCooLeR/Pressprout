-- Both IDs are equality predicates. Keep package_id first so InnoDB keeps
-- its existing site-first foreign-key index available for rollback.
CREATE INDEX download_audit_package_time_idx ON download_audit(package_id,site_id,occurred_at);
