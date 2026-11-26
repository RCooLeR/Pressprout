CREATE INDEX published_field_values_decimal_idx ON published_field_values(field_id,decimal_value,content_id,revision) WHERE decimal_value IS NOT NULL;
