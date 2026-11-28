DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM theme_activations WHERE activated_at IS NOT NULL) THEN
    RAISE EXCEPTION 'retained theme activation times require a verified pre-update backup';
  END IF;
  ALTER TABLE theme_activations DROP COLUMN activated_at;
END $$;
