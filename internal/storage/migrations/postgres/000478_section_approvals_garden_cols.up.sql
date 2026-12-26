ALTER TABLE section_public_approvals
    ADD COLUMN garden_id UUID NULL,
    ADD COLUMN all_gardens BOOLEAN NOT NULL DEFAULT FALSE;
