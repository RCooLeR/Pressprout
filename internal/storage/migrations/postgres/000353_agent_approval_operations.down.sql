DELETE FROM agent_requests WHERE operation NOT IN ('publish','unpublish','schedule','cancelSchedule','trashArticle') OR OCTET_LENGTH(arguments) > 4096;
ALTER TABLE agent_requests
 DROP CONSTRAINT IF EXISTS agent_requests_operation_check,
 DROP CONSTRAINT IF EXISTS agent_requests_arguments_check,
 ADD CONSTRAINT agent_requests_operation_check CHECK (operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle')),
 ADD CONSTRAINT agent_requests_arguments_check CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 4096);
