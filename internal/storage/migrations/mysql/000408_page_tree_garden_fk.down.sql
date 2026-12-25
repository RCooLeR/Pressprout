ALTER TABLE page_tree
    DROP FOREIGN KEY page_tree_garden_fkey,
    MODIFY COLUMN garden_id BINARY(16) NULL;
