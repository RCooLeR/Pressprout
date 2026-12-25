ALTER TABLE translation_groups
    DROP INDEX translation_groups_garden_fk_idx,
    DROP INDEX translation_groups_garden_unique,
    DROP COLUMN garden_id;
