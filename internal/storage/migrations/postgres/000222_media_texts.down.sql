DO $$
BEGIN
  LOCK TABLE media_texts IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM media_texts) THEN
    RAISE EXCEPTION 'retained media alt text and captions require a verified pre-update backup';
  END IF;
  DROP TABLE media_texts;
END $$;
