ALTER TABLE section_public_approvals
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT section_approvals_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
CREATE INDEX section_approvals_garden_idx ON section_public_approvals (site_id, garden_id, content_id);
