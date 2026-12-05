DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM agent_settings) THEN RAISE EXCEPTION 'retained agent settings require a verified pre-update backup'; END IF;
 DROP TABLE agent_settings;
END $$;
