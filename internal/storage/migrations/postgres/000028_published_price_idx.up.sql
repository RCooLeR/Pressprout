CREATE INDEX published_field_values_price_idx ON published_field_values(field_id,currency,decimal_value,content_id,revision) WHERE currency IS NOT NULL AND decimal_value IS NOT NULL;
