ALTER TABLE page_tree
    DROP FOREIGN KEY page_tree_garden_fkey,
    DROP INDEX page_tree_garden_fk_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
