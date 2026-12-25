-- require_single_garden_groups
ALTER TABLE translation_groups
    DROP FOREIGN KEY translation_groups_garden_fkey,
    MODIFY COLUMN garden_id BINARY(16) NULL;
