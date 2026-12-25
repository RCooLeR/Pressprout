ALTER TABLE content_items
    DROP FOREIGN KEY content_items_garden_fkey,
    MODIFY COLUMN garden_id BINARY(16) NULL;
