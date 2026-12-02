DO $$
DECLARE old_name text; matches integer;
BEGIN
 SELECT COUNT(*),MIN(c.conname::text) INTO matches,old_name FROM pg_constraint c
 WHERE c.conrelid='site_api_key_events'::regclass AND c.contype='c'
 AND c.conkey=ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid=c.conrelid AND attname='operation_id')]::smallint[]
 AND regexp_replace(regexp_replace(lower(pg_get_expr(c.conbin,c.conrelid)),'::(text|character varying)(\[\])?','','g'),'[()"[:space:]]','','g')='operation_id=anyarray['''',''article'',''save'',''unsupported'']';
 IF matches<>1 THEN RAISE EXCEPTION 'expected one owned personal key operation constraint'; END IF;
 EXECUTE format('ALTER TABLE site_api_key_events DROP CONSTRAINT %I, ADD CONSTRAINT site_api_key_history_events CHECK(operation_id IN ('''',''article'',''save'',''unsupported'',''history''))',old_name);
END $$;
