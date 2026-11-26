ALTER TABLE published_field_values
  ADD INDEX published_field_values_integer_idx (field_id,integer_value,content_id,revision),
  ADD INDEX published_field_values_decimal_idx (field_id,decimal_value,content_id,revision),
  ADD INDEX published_field_values_boolean_idx (field_id,boolean_value,content_id,revision),
  ADD INDEX published_field_values_price_idx (field_id,currency,decimal_value,content_id,revision),
  DROP INDEX published_field_values_numeric_idx,
  DROP COLUMN numeric_value;
