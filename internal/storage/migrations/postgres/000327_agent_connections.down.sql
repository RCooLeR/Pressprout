DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM agent_connections) THEN RAISE EXCEPTION 'retained agent connections require a verified pre-update backup'; END IF;
 DROP TABLE agent_connections;
END $$;
