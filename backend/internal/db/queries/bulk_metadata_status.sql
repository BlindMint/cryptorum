INSERT INTO reading_progress (book_id, status, percent, speed_reader_percent, updated_at, owner_user_id)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(book_id, owner_user_id) DO UPDATE SET status=excluded.status,
    percent=excluded.percent, speed_reader_percent=excluded.speed_reader_percent, updated_at=excluded.updated_at
