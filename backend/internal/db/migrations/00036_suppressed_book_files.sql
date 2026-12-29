-- +goose Up
CREATE TABLE IF NOT EXISTS suppressed_book_file (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    library_id INTEGER NOT NULL,
    path TEXT NOT NULL,
    file_name TEXT NOT NULL DEFAULT '',
    file_hash TEXT NOT NULL DEFAULT '',
    hash_algorithm TEXT NOT NULL DEFAULT '',
    file_size INTEGER NOT NULL DEFAULT 0,
    book_title TEXT NOT NULL DEFAULT '',
    book_authors TEXT NOT NULL DEFAULT '[]',
    format TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT 'deleted',
    created_at INTEGER NOT NULL,
    owner_user_id INTEGER NOT NULL DEFAULT 1,
    FOREIGN KEY (library_id) REFERENCES library(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_suppressed_book_file_library_path
    ON suppressed_book_file(library_id, path);

CREATE INDEX IF NOT EXISTS idx_suppressed_book_file_library_hash
    ON suppressed_book_file(library_id, file_hash);

-- +goose Down
DROP INDEX IF EXISTS idx_suppressed_book_file_library_hash;
DROP INDEX IF EXISTS idx_suppressed_book_file_library_path;
DROP TABLE IF EXISTS suppressed_book_file;
