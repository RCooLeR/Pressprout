ALTER TABLE agent_requests
 DROP CHECK agent_requests_operation_chk,
 DROP CHECK agent_requests_arguments_chk,
 MODIFY COLUMN arguments TEXT NOT NULL,
 ADD CONSTRAINT agent_requests_chk_1 CHECK (operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle')),
 ADD CONSTRAINT agent_requests_chk_2 CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 4096);
