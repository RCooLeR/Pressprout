CREATE INDEX published_field_values_boolean_idx ON published_field_values(field_id,boolean_value,content_id,revision) WHERE boolean_value IS NOT NULL;
