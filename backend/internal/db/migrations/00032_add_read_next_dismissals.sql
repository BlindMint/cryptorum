-- +goose Up
CREATE TABLE read_next_dismissal (
    book_id INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
    owner_user_id INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (owner_user_id, book_id)
);

-- +goose Down
DROP TABLE read_next_dismissal;
