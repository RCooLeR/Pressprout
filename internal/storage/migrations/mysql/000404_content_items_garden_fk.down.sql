ALTER TABLE content_items
    DROP FOREIGN KEY content_items_garden_fkey,
    DROP INDEX content_items_garden_fk_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
