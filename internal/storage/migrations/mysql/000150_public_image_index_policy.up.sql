-- The lookup index supports bounded upgrade batches and readiness checks.
ALTER TABLE published_items ADD COLUMN noimageindex BOOLEAN NULL,
  ADD INDEX pending_image_index_policy(noimageindex,content_id);
