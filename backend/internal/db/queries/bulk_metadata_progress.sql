SELECT COALESCE(status,'unread'), COALESCE(percent,0), COALESCE(speed_reader_percent,0)
FROM reading_progress WHERE book_id=? AND owner_user_id=?
