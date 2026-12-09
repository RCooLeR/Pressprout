-- Expand the agent approval inbox to support high-impact site operations
-- (cache purge, visual site design saves, content type creation & schema updates)
-- and larger JSON argument payloads (up to 64 KiB).
ALTER TABLE agent_requests
 DROP CONSTRAINT IF EXISTS agent_requests_operation_check,
 DROP CONSTRAINT IF EXISTS agent_requests_arguments_check,
 ADD CONSTRAINT agent_requests_operation_check CHECK (operation IN (
  'publish','unpublish','schedule','cancelSchedule','trashArticle',
  'purgeCache','saveSiteDesign','createContentType','updateContentTypeSchema'
 )),
 ADD CONSTRAINT agent_requests_arguments_check CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 65536);
