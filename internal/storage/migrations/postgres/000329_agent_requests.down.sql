DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM agent_requests) THEN RAISE EXCEPTION 'retained agent requests require a verified pre-update backup'; END IF;
 DROP TABLE agent_requests;
END $$;
