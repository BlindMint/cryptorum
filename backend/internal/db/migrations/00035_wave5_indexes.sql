-- +goose Up
CREATE INDEX IF NOT EXISTS idx_reading_progress_updated_book
    ON reading_progress(owner_user_id, updated_at DESC, book_id);

CREATE INDEX IF NOT EXISTS idx_book_file_book_missing
    ON book_file(book_id, missing_at, format);

-- +goose Down
DROP INDEX IF EXISTS idx_book_file_book_missing;
DROP INDEX IF EXISTS idx_reading_progress_updated_book;
