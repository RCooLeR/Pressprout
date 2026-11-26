CREATE INDEX published_field_values_instant_idx ON published_field_values(field_id,instant_value,content_id,revision) WHERE instant_value IS NOT NULL;
