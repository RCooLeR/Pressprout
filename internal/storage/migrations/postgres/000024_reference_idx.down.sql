DO $$ BEGIN RAISE EXCEPTION 'hybrid migrations cannot be reversed, restore a verified backup'; END $$;
