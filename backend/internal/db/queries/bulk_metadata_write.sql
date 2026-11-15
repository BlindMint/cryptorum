INSERT INTO book_metadata (book_id, authors, publisher, language, series, series_number,
    series_number_display, rating, tags, genres, locked_fields, metadata_updated_at, owner_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(book_id) DO UPDATE SET
    authors=CASE WHEN ? THEN excluded.authors ELSE book_metadata.authors END,
    publisher=CASE WHEN ? THEN excluded.publisher ELSE book_metadata.publisher END,
    language=CASE WHEN ? THEN excluded.language ELSE book_metadata.language END,
    series=CASE WHEN ? THEN excluded.series ELSE book_metadata.series END,
    series_number=CASE WHEN ? THEN excluded.series_number ELSE book_metadata.series_number END,
    series_number_display=CASE WHEN ? THEN excluded.series_number_display ELSE book_metadata.series_number_display END,
    rating=CASE WHEN ? THEN excluded.rating ELSE book_metadata.rating END,
    tags=CASE WHEN ? THEN excluded.tags ELSE book_metadata.tags END,
    genres=CASE WHEN ? THEN excluded.genres ELSE book_metadata.genres END,
    locked_fields=excluded.locked_fields, metadata_updated_at=excluded.metadata_updated_at
