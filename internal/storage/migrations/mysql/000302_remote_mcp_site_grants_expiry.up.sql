ALTER TABLE remote_mcp_site_grants ADD INDEX remote_mcp_site_grants_expiry(site_id,expires_at,grant_id);
