-- +goose Up
-- Recreate book_fts as a standalone FTS5 table kept in sync with book_metadata
-- via triggers, eliminating external-content delete corruption and stale search
-- results after metadata edits or deletions.
DROP TABLE IF EXISTS book_fts;

CREATE VIRTUAL TABLE book_fts USING fts5(
    title,
    authors,
    description,
    series
);

INSERT INTO book_fts(rowid, title, authors, description, series)
SELECT
    id,
    COALESCE(title, ''),
    COALESCE(authors, ''),
    COALESCE(description, ''),
    COALESCE(series, '')
FROM book_metadata
WHERE title IS NOT NULL AND title != '';

-- +goose StatementBegin
CREATE TRIGGER book_fts_after_insert AFTER INSERT ON book_metadata
BEGIN
    DELETE FROM book_fts WHERE rowid = NEW.id;
    INSERT INTO book_fts(rowid, title, authors, description, series)
    SELECT NEW.id, COALESCE(NEW.title, ''), COALESCE(NEW.authors, ''), COALESCE(NEW.description, ''), COALESCE(NEW.series, '')
    WHERE NEW.title IS NOT NULL AND NEW.title != '';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER book_fts_after_update AFTER UPDATE OF title, authors, description, series ON book_metadata
BEGIN
    DELETE FROM book_fts WHERE rowid = OLD.id;
    INSERT INTO book_fts(rowid, title, authors, description, series)
    SELECT NEW.id, COALESCE(NEW.title, ''), COALESCE(NEW.authors, ''), COALESCE(NEW.description, ''), COALESCE(NEW.series, '')
    WHERE NEW.title IS NOT NULL AND NEW.title != '';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER book_fts_after_delete AFTER DELETE ON book_metadata
BEGIN
    DELETE FROM book_fts WHERE rowid = OLD.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS book_fts_after_delete;
DROP TRIGGER IF EXISTS book_fts_after_update;
DROP TRIGGER IF EXISTS book_fts_after_insert;
DROP TABLE IF EXISTS book_fts;

CREATE VIRTUAL TABLE book_fts USING fts5(
    title,
    authors,
    description,
    series,
    content='book_metadata',
    content_rowid='id'
);
