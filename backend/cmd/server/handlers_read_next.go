package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"

	"cryptorum/internal/db"
	"cryptorum/internal/readnext"
)

type readNextBookResponse struct {
	dashboardBookResponse
	Series              string  `json:"series"`
	SeriesNumber        float64 `json:"series_number"`
	SeriesNumberDisplay string  `json:"series_number_display"`
	AfterID             int64   `json:"after_id"`
	AfterTitle          string  `json:"after_title"`
	FinishedAt          int64   `json:"finished_at"`
}

type readNextResponse struct {
	Books          []readNextBookResponse `json:"books"`
	DismissedCount int                    `json:"dismissed_count"`
	HasMore        bool                   `json:"has_more"`
}

func getReadNextHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerID := userIDForScopedRows(current)
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	args := append([]interface{}{ownerID, ownerID}, ownerArgs...)
	args = append(args, ownerID)
	rows, err := appDB.QueryContext(r.Context(), fmt.Sprintf(db.ReadNextBooksSQL, bookCatalogAudioVisibilitySQL, ownerClause), args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch read next books")
		return
	}
	defer rows.Close()
	books := make(map[int64]readNextBookResponse)
	var entries []readnext.Book
	for rows.Next() {
		var book readNextBookResponse
		var speedPercent float64
		var seriesNumber sql.NullFloat64
		var dismissed, excluded, opened, visible int
		err = rows.Scan(&book.ID, &book.LibraryID, &book.AddedAt, &book.Title, &book.Authors, &book.CoverPath, &book.CoverUpdatedOn,
			&book.Status, &book.Percent, &speedPercent, &book.LastReadAt, &book.Series, &seriesNumber, &book.SeriesNumberDisplay,
			&book.Format, &dismissed, &excluded, &opened, &visible)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to read series metadata")
			return
		}
		book.SeriesNumber = seriesNumber.Float64
		number := seriesNumber.Float64
		if !seriesNumber.Valid {
			// A real volume 0 is valid; NULL numbering remains ambiguous.
			number = math.NaN()
		}
		book.Opened = opened == 1
		books[book.ID] = book
		finished := book.Status == "finished"
		entries = append(entries, readnext.Book{ID: book.ID, Series: book.Series, Number: number, Finished: finished,
			InProgress: !finished && (book.Status == "reading" || book.Percent > 0 || speedPercent > 0),
			Available:  book.Format != "" && visible == 1 && excluded == 0, Dismissed: dismissed == 1, UpdatedAt: book.LastReadAt})
	}
	if rows.Err() != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to read series metadata")
		return
	}
	// Close before issuing another query, including on single-connection databases.
	rows.Close()
	response := readNextResponse{Books: make([]readNextBookResponse, 0)}
	err = appDB.QueryRowContext(r.Context(), db.CountReadNextDismissalsSQL, ownerID).Scan(&response.DismissedCount)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch dismissed suggestions")
		return
	}
	limit := parseDashboardLimit(r, 12)
	for _, suggestion := range readnext.Select(entries) {
		if len(response.Books) == limit {
			response.HasMore = true
			break
		}
		book := books[suggestion.BookID]
		book.AfterID = suggestion.AfterID
		book.AfterTitle = books[suggestion.AfterID].Title
		book.FinishedAt = suggestion.FinishedAt
		response.Books = append(response.Books, book)
	}
	jsonResponse(w, http.StatusOK, response)
}

func dismissReadNextHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		BookID int64 `json:"book_id"`
	}
	if json.NewDecoder(r.Body).Decode(&request) != nil || request.BookID <= 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	current := getUserFromContext(r.Context())
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	args := append([]interface{}{userIDForScopedRows(current), request.BookID}, ownerArgs...)
	result, err := appDB.ExecContext(r.Context(), fmt.Sprintf(db.DismissReadNextSQL, ownerClause), args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to dismiss suggestion")
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		// Repeated dismissal is harmless; do not disclose inaccessible book details.
		var exists int
		_ = appDB.QueryRowContext(r.Context(), db.ReadNextDismissedBookSQL, request.BookID, userIDForScopedRows(current)).Scan(&exists)
		if exists == 0 {
			errorResponse(w, http.StatusNotFound, "Book not found")
			return
		}
	}
	jsonResponse(w, http.StatusOK, map[string]bool{"dismissed": true})
}

func restoreReadNextHandler(w http.ResponseWriter, r *http.Request) {
	_, err := appDB.ExecContext(r.Context(), db.RestoreReadNextSQL, userIDForScopedRows(getUserFromContext(r.Context())))
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to restore suggestions")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]bool{"restored": true})
}
