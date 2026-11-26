-- An unknown policy stays out of discovery until migrate reads its revision.
ALTER TABLE published_items ADD COLUMN noimageindex BOOLEAN;
CREATE INDEX pending_image_index_policy ON published_items(content_id) WHERE noimageindex IS NULL;
