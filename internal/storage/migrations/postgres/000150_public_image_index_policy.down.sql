-- The immutable revision retains the original policy after a downgrade.
ALTER TABLE published_items DROP COLUMN noimageindex;
