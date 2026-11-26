-- Install the validated replacement before dropping the old constraint in v77.
ALTER TABLE published_field_values
  ADD CONSTRAINT published_field_values_tuple_fk
  FOREIGN KEY (content_id,type_id,revision,publication_generation)
  REFERENCES published_items(content_id,type_id,revision,publication_generation)
  ON DELETE CASCADE ON UPDATE CASCADE;
