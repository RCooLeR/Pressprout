DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM theme_activations WHERE actor_id IS NOT NULL) THEN
    RAISE EXCEPTION 'retained theme activation attribution requires a verified pre-update backup';
  END IF;
  ALTER TABLE theme_activations DROP COLUMN actor_id;
END $$;
