SELECT b.id, COALESCE(bm.title, ''), COALESCE(bm.authors, '[]'),
       COALESCE(bm.publisher, ''), COALESCE(bm.language, ''), COALESCE(bm.series, ''),
       COALESCE(bm.series_number, 0), COALESCE(bm.series_number_display, ''),
       COALESCE(bm.rating, 0), COALESCE(bm.tags, '[]'), COALESCE(bm.genres, '[]'),
       COALESCE(rp.status, 'unread'), COALESCE(rp.percent, 0), COALESCE(rp.speed_reader_percent, 0)
FROM book b
LEFT JOIN book_metadata bm ON bm.book_id = b.id
LEFT JOIN reading_progress rp ON rp.book_id = b.id AND rp.owner_user_id = ?
WHERE b.id IN (%s)
