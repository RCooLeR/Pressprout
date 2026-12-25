ALTER TABLE page_tree
    DROP CONSTRAINT page_tree_garden_fkey,
    ALTER COLUMN garden_id DROP NOT NULL;
