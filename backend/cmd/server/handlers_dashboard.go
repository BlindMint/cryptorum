package main

import (
	"context"
	"net/http"
	"strconv"
)

type dashboardSummaryResponse struct {
	TotalBooks int64 `json:"total_books"`
	Libraries  int64 `json:"libraries"`
	Reading    int64 `json:"reading"`
	Finished   int64 `json:"finished"`
}

type dashboardBookResponse struct {
	ID             int64   `json:"id"`
	LibraryID      int64   `json:"library_id"`
	AddedAt        int64   `json:"added_at"`
	Title          string  `json:"title"`
	Authors        string  `json:"authors"`
	CoverPath      string  `json:"cover_path"`
	CoverUpdatedOn int64   `json:"cover_updated_on"`
	Status         string  `json:"status"`
	Percent        float64 `json:"percent"`
	Opened         bool    `json:"opened"`
	LastReadAt     int64   `json:"last_read_at"`
	Format         string  `json:"format"`
	ResumeFileID   int64   `json:"resume_file_id,omitempty"`
}

type dashboardBooksResponse struct {
	Books   []dashboardBookResponse `json:"books"`
	Offset  int                     `json:"offset"`
	Limit   int                     `json:"limit"`
	HasMore bool                    `json:"has_more"`
}

func parseDashboardLimit(r *http.Request, defaultLimit int) int {
	limit := defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 200 {
			limit = parsed
		}
	}
	return limit
}

func getDashboardSummaryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerClause, ownerArgs := userOwnershipClause(current, "l")

	var summary dashboardSummaryResponse
	_ = appDB.QueryRowContext(r.Context(), `
		SELECT COUNT(DISTINCT b.id)
		FROM book b
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+`
		  AND `+bookCatalogAudioVisibilitySQL+`
	`, ownerArgs...).Scan(&summary.TotalBooks)

	_ = appDB.QueryRowContext(r.Context(), `
		SELECT COUNT(*)
		FROM library l
		WHERE `+ownerClause, ownerArgs...).Scan(&summary.Libraries)

	progressArgs := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	_ = appDB.QueryRowContext(r.Context(), `
		SELECT
			COUNT(DISTINCT CASE WHEN rp.status = 'reading' THEN rp.book_id END),
			COUNT(DISTINCT CASE WHEN rp.status = 'finished' THEN rp.book_id END)
		FROM reading_progress rp
		JOIN book b ON rp.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE rp.owner_user_id = ? AND `+ownerClause+`
		  AND `+bookCatalogAudioVisibilitySQL+`
	`, progressArgs...).Scan(&summary.Reading, &summary.Finished)

	jsonResponse(w, http.StatusOK, summary)
}

func getDiscoverBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	limit := parseDashboardLimit(r, 12)
	ownerClause, ownerArgs := userOwnershipClause(current, "l")

	baseFrom := `
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?`
	baseWhere := ` WHERE ` + ownerClause + `
		AND COALESCE(l.exclude_from_suggestions, 0) = 0
		AND ` + bookCatalogAudioVisibilitySQL

	books, err := fetchDiscoverBooksContext(r.Context(), baseFrom, baseWhere, ownerArgs, userIDForScopedRows(current), 0, limit)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch discovery books")
		return
	}

	jsonResponse(w, http.StatusOK, dashboardBooksResponse{
		Books:   books,
		Offset:  0,
		Limit:   limit,
		HasMore: false,
	})
}

func fetchDiscoverBooks(baseFrom, baseWhere string, ownerArgs []interface{}, progressOwnerID int64, seed int64, limit int) ([]dashboardBookResponse, error) {
	return fetchDiscoverBooksContext(context.Background(), baseFrom, baseWhere, ownerArgs, progressOwnerID, seed, limit)
}

func fetchDiscoverBooksContext(ctx context.Context, baseFrom, baseWhere string, ownerArgs []interface{}, progressOwnerID int64, _ int64, limit int) ([]dashboardBookResponse, error) {
	if limit <= 0 {
		return []dashboardBookResponse{}, nil
	}

	args := append([]interface{}{progressOwnerID}, ownerArgs...)
	args = append(args, limit)
	query := `
		SELECT DISTINCT b.id, b.library_id, b.added_at,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(bm.cover_updated_on, 0) as cover_updated_on,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       COALESCE(rp.file_id, 0) as resume_file_id` + baseFrom + baseWhere + `
		ORDER BY RANDOM()
		LIMIT ?`

	rows, err := appDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	books := make([]dashboardBookResponse, 0, limit)
	seenBookIDs := make(map[int64]bool, limit)
	for rows.Next() {
		var book dashboardBookResponse
		var opened int
		if err := rows.Scan(&book.ID, &book.LibraryID, &book.AddedAt, &book.Title, &book.Authors, &book.CoverPath, &book.CoverUpdatedOn, &book.Status, &book.Percent, &opened, &book.LastReadAt, &book.Format, &book.ResumeFileID); err != nil {
			return nil, err
		}
		if seenBookIDs[book.ID] {
			continue
		}
		seenBookIDs[book.ID] = true
		book.Opened = opened == 1
		books = append(books, book)
	}
	return books, rows.Err()
}
