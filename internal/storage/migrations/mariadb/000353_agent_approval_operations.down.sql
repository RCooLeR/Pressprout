ALTER TABLE agent_requests
 MODIFY COLUMN operation VARCHAR(32) NOT NULL CHECK (operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle')),
 MODIFY COLUMN arguments TEXT NOT NULL CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 4096);
