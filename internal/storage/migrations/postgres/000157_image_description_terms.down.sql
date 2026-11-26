DO $$
BEGIN
  LOCK TABLE image_descriptions, image_description_terms IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM image_descriptions WHERE OCTET_LENGTH(description)>0) THEN
    RAISE EXCEPTION 'retained image descriptions require a verified pre-update backup';
  END IF;
  DROP TABLE image_description_terms;
END $$;
