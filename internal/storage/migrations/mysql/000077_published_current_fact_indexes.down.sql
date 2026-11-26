-- Restore the validated legacy constraint before removing the cascade in v76 down.
ALTER TABLE published_field_values
  ADD CONSTRAINT published_field_values_legacy_tuple_fk
  FOREIGN KEY (content_id,type_id,revision,publication_generation)
  REFERENCES published_items(content_id,type_id,revision,publication_generation)
  ON DELETE CASCADE,
  DROP INDEX published_field_values_numeric_idx,
  DROP INDEX published_field_values_date_idx,
  DROP INDEX published_field_values_instant_idx,
  DROP INDEX published_field_values_reference_idx,
  DROP INDEX published_field_values_text_hash_idx,
  ADD INDEX published_field_values_numeric_idx (field_id,currency,numeric_value,content_id,revision),
  ADD INDEX published_field_values_date_idx (field_id,date_value,content_id,revision),
  ADD INDEX published_field_values_instant_idx (field_id,instant_value,content_id,revision),
  ADD INDEX published_field_values_reference_idx (field_id,reference_value,content_id,revision),
  ADD INDEX published_field_values_text_hash_idx (field_id,text_hash,content_id,revision);
