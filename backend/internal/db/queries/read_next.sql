SELECT b.id, b.library_id, b.added_at,
       COALESCE(bm.title, ''), COALESCE(bm.authors, '[]'),
       COALESCE(bm.cover_path, ''), COALESCE(bm.cover_updated_on, 0),
       COALESCE(rp.status, 'unread'), COALESCE(rp.percent, 0),
       COALESCE(rp.speed_reader_percent, 0), COALESCE(rp.updated_at, 0),
       bm.series, bm.series_number, COALESCE(bm.series_number_display, ''),
       COALESCE((SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY CASE LOWER(bf.format) WHEN 'epub' THEN 1 WHEN 'pdf' THEN 2 WHEN 'cbz' THEN 3 WHEN 'cbr' THEN 4 WHEN 'cb7' THEN 5 WHEN 'cbt' THEN 6 WHEN 'azw3' THEN 7 WHEN 'mobi' THEN 8 WHEN 'txt' THEN 9 ELSE 10 END, bf.format LIMIT 1), ''),
       CASE WHEN dismissal.book_id IS NOT NULL THEN 1 ELSE 0 END,
       COALESCE(l.exclude_from_suggestions, 0),
       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END,
       CASE WHEN %s THEN 1 ELSE 0 END
FROM book b
JOIN library l ON b.library_id = l.id
JOIN book_metadata bm ON bm.book_id = b.id
LEFT JOIN reading_progress rp ON rp.book_id = b.id AND rp.owner_user_id = ?
LEFT JOIN read_next_dismissal dismissal ON dismissal.book_id = b.id AND dismissal.owner_user_id = ?
WHERE %s AND TRIM(COALESCE(bm.series, '')) != ''
  AND bm.series IN (
      SELECT completed.series
      FROM book_metadata completed
      JOIN reading_progress progress ON progress.book_id = completed.book_id
      WHERE progress.owner_user_id = ? AND progress.status = 'finished'
  )
