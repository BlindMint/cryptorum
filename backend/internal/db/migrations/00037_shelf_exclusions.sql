-- +goose Up
CREATE TABLE IF NOT EXISTS book_shelf_exclusion (
    book_id INTEGER NOT NULL,
    shelf_id INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (book_id, shelf_id),
    FOREIGN KEY (book_id) REFERENCES book(id) ON DELETE CASCADE,
    FOREIGN KEY (shelf_id) REFERENCES shelf(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_book_shelf_exclusion_shelf
    ON book_shelf_exclusion(shelf_id);

-- +goose Down
DROP INDEX IF EXISTS idx_book_shelf_exclusion_shelf;
DROP TABLE IF EXISTS book_shelf_exclusion;
