ALTER TABLE published_field_values
  DROP FOREIGN KEY {{legacy_publication_tuple_fk}},
  DROP INDEX published_field_values_numeric_idx,
  DROP INDEX published_field_values_date_idx,
  DROP INDEX published_field_values_instant_idx,
  DROP INDEX published_field_values_reference_idx,
  DROP INDEX published_field_values_text_hash_idx,
  ADD INDEX published_field_values_numeric_idx (field_id,currency,numeric_value,content_id),
  ADD INDEX published_field_values_date_idx (field_id,date_value,content_id),
  ADD INDEX published_field_values_instant_idx (field_id,instant_value,content_id),
  ADD INDEX published_field_values_reference_idx (field_id,reference_value,content_id),
  ADD INDEX published_field_values_text_hash_idx (field_id,text_hash,content_id);
