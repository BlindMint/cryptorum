SELECT bf.id,bf.book_id,bf.path,bf.format,bf.size,bf.last_modified,
       COALESCE(bm.title,''),COALESCE(bm.cover_path,''),COALESCE(bm.cover_updated_on,0),
       COALESCE(rp.status,'unread'),COALESCE(rp.percent,0),l.id,l.name
FROM book_file bf JOIN book b ON b.id=bf.book_id JOIN library l ON l.id=b.library_id
LEFT JOIN book_metadata bm ON bm.book_id=b.id
LEFT JOIN reading_progress rp ON rp.book_id=b.id AND rp.owner_user_id=?
WHERE bf.missing_at IS NULL AND (%s) AND (%s)
ORDER BY bf.id
