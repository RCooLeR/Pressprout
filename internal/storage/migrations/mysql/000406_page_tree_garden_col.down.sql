ALTER TABLE page_tree
    DROP INDEX page_tree_garden_fk_idx,
    DROP COLUMN garden_id;
