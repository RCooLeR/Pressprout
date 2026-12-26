-- require_main_unshared_sections
ALTER TABLE section_public_approvals
    DROP FOREIGN KEY section_approvals_garden_fkey,
    DROP KEY section_approvals_garden_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
