-- Bit 8192 is the agents capability: connecting an AI agent to the site over
-- remote MCP. It is not an OAuth scope and personal keys never hold it.
ALTER TABLE site_roles
DROP CONSTRAINT site_roles_area_capabilities,
ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 16383);
