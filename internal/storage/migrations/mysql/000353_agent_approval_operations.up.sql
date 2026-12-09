ALTER TABLE agent_requests
 DROP CHECK agent_requests_chk_1,
 DROP CHECK agent_requests_chk_2,
 MODIFY COLUMN arguments MEDIUMTEXT NOT NULL,
 ADD CONSTRAINT agent_requests_operation_chk CHECK (operation IN (
  'publish','unpublish','schedule','cancelSchedule','trashArticle',
  'purgeCache','saveSiteDesign','createContentType','updateContentTypeSchema'
 )),
 ADD CONSTRAINT agent_requests_arguments_chk CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 65536);
