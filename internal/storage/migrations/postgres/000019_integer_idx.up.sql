CREATE INDEX published_field_values_integer_idx ON published_field_values(field_id,integer_value,content_id,revision) WHERE integer_value IS NOT NULL;
