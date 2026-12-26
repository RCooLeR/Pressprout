ALTER TABLE public_forms
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY public_forms_garden_idx (site_id, garden_id, form_key),
    ADD CONSTRAINT public_forms_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
