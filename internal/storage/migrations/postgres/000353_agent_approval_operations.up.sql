ALTER TABLE agent_requests
 DROP CONSTRAINT IF EXISTS agent_requests_operation_check,
 DROP CONSTRAINT IF EXISTS agent_requests_arguments_check,
 ADD CONSTRAINT agent_requests_operation_check CHECK (operation IN (
  'publish','unpublish','schedule','cancelSchedule','trashArticle',
  'purgeCache','saveSiteDesign','createContentType','updateContentTypeSchema'
 )),
 ADD CONSTRAINT agent_requests_arguments_check CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 65536);
