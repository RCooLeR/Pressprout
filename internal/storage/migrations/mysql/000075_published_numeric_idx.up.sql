ALTER TABLE published_field_values
  ADD COLUMN numeric_value DECIMAL(38,12) GENERATED ALWAYS AS (COALESCE(decimal_value,integer_value,boolean_value)) STORED,
  ADD INDEX published_field_values_numeric_idx (field_id,currency,numeric_value,content_id,revision),
  DROP INDEX published_field_values_integer_idx,
  DROP INDEX published_field_values_decimal_idx,
  DROP INDEX published_field_values_boolean_idx,
  DROP INDEX published_field_values_price_idx;
