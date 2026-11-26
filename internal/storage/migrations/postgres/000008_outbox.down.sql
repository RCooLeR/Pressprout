DO $$ BEGIN RAISE EXCEPTION 'core migrations cannot be reversed, restore a verified backup'; END $$;

