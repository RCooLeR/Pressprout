DO $$ BEGIN RAISE EXCEPTION 'retained type schema versions and pending updates require this binary, restore a verified pre-update backup'; END $$;
