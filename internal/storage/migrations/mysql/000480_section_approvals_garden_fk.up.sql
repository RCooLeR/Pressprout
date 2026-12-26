ALTER TABLE section_public_approvals
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY section_approvals_garden_idx (site_id, garden_id, content_id),
    ADD CONSTRAINT section_approvals_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
