INSERT OR IGNORE INTO read_next_dismissal (book_id, owner_user_id)
SELECT b.id, ? FROM book b JOIN library l ON l.id = b.library_id
WHERE b.id = ? AND %s
