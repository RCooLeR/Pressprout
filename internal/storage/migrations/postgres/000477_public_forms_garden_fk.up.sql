ALTER TABLE public_forms
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT public_forms_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
CREATE INDEX public_forms_garden_idx ON public_forms (site_id, garden_id, form_key);
