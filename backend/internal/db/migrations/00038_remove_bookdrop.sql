-- +goose Up
DROP TABLE IF EXISTS bookdrop_file;

-- +goose Down
CREATE TABLE IF NOT EXISTS bookdrop_file (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    filename TEXT NOT NULL,
    path TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    error TEXT,
    added_at INTEGER NOT NULL
);
