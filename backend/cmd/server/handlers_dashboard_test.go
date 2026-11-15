package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cryptorum/internal/db"
)

func setupDashboardHandlerTestDB(t *testing.T) {
	t.Helper()

	previousDB := appDB
	testDB, err := db.New(t.TempDir())
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	appDB = testDB
	t.Cleanup(func() {
		_ = testDB.Close()
		appDB = previousDB
	})

	mustExec(t, `
		INSERT INTO library (id, name, owner_user_id, exclude_from_suggestions)
		VALUES
			(1, 'Owner 1', 1, 0),
			(2, 'Owner 2', 2, 0),
			(3, 'Hidden', 1, 1)
	`)
	insertDashboardBook(t, 1, 1, 1, "Owner One Book", `["Owner One"]`, `["Fiction"]`, "reading", 100)
	insertDashboardBook(t, 2, 2, 2, "Owner Two Book", `["Owner Two"]`, `["History"]`, "finished", 220)
	insertDashboardBook(t, 3, 3, 1, "Hidden Book", `["Hidden Author"]`, `["Hidden Genre"]`, "reading", 330)
}

func mustExec(t *testing.T, query string, args ...interface{}) {
	t.Helper()
	if _, err := appDB.Exec(query, args...); err != nil {
		t.Fatalf("exec query: %v", err)
	}
}

func insertDashboardBook(t *testing.T, bookID, libraryID, ownerID int64, title, authors, genres, status string, addedAt int64) {
	t.Helper()
	mustExec(t, `
		INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id)
		VALUES (?, ?, ?, ?, ?)
	`, bookID, libraryID, addedAt, addedAt, ownerID)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id)
		VALUES (?, ?, ?, 'epub', 123, ?, ?, ?)
	`, bookID, bookID, title+".epub", title+"-hash", addedAt, ownerID)
	mustExec(t, `
		INSERT INTO book_metadata (book_id, title, authors, genres, page_count, owner_user_id)
		VALUES (?, ?, ?, ?, 10, ?)
	`, bookID, title, authors, genres, ownerID)
	mustExec(t, `
		INSERT INTO reading_progress (book_id, percent, status, updated_at, owner_user_id)
		VALUES (?, 50, ?, ?, ?)
	`, bookID, status, addedAt, ownerID)
}

func requestWithUser(path string, user *AppUser) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return req.WithContext(authContextWithUser(req.Context(), user))
}

func TestDashboardSummaryScopesToCurrentUser(t *testing.T) {
	setupDashboardHandlerTestDB(t)

	rec := httptest.NewRecorder()
	getDashboardSummaryHandler(rec, requestWithUser("/api/dashboard/summary", &AppUser{ID: 2}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var summary dashboardSummaryResponse
	if err := json.NewDecoder(rec.Body).Decode(&summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.TotalBooks != 1 || summary.Libraries != 1 || summary.Reading != 0 || summary.Finished != 1 {
		t.Fatalf("unexpected scoped summary: %+v", summary)
	}
}

func TestDashboardSummaryAdminSeesAllLibraries(t *testing.T) {
	setupDashboardHandlerTestDB(t)

	rec := httptest.NewRecorder()
	getDashboardSummaryHandler(rec, requestWithUser("/api/dashboard/summary", &AppUser{ID: 1, IsAdmin: true}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var summary dashboardSummaryResponse
	if err := json.NewDecoder(rec.Body).Decode(&summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.TotalBooks != 3 || summary.Libraries != 3 || summary.Reading != 2 || summary.Finished != 0 {
		t.Fatalf("unexpected admin summary: %+v", summary)
	}
}

func TestDiscoverBooksSingleUserSeesAllNonHiddenLibraries(t *testing.T) {
	setupDashboardHandlerTestDB(t)

	rec := httptest.NewRecorder()
	getDiscoverBooksHandler(rec, requestWithUser("/api/books/discover?limit=10", &AppUser{ID: 1}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response dashboardBooksResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode discovery response: %v", err)
	}
	if len(response.Books) != 2 {
		t.Fatalf("expected two discoverable books, got %+v", response.Books)
	}
	bookIDs := make(map[int64]bool, len(response.Books))
	for _, book := range response.Books {
		bookIDs[book.ID] = true
	}
	if !bookIDs[1] || !bookIDs[2] {
		t.Fatalf("expected books from all non-hidden libraries, got %+v", response.Books)
	}
}

func TestDiscoverBooksDeduplicatesExactBookRows(t *testing.T) {
	setupDashboardHandlerTestDB(t)

	baseFrom := `
		FROM book b
		JOIN library l ON b.library_id = l.id
		JOIN (SELECT 1 AS duplicate_marker UNION ALL SELECT 2) duplicate_rows ON 1 = 1
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		LEFT JOIN (
			SELECT book_id, MIN(format) AS format
			FROM book_file
			WHERE missing_at IS NULL
			GROUP BY book_id
		) bf ON b.id = bf.book_id`
	baseWhere := `
		WHERE l.owner_user_id = ?
		  AND l.exclude_from_suggestions = 0
		  AND EXISTS (
			SELECT 1 FROM book_file active_bf
			WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL
		  )`

	books, err := fetchDiscoverBooks(baseFrom, baseWhere, []interface{}{int64(1)}, 1, 1, 10)
	if err != nil {
		t.Fatalf("fetch discover books: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("expected one unique discover book, got %+v", books)
	}
	if books[0].ID != 1 {
		t.Fatalf("expected visible owner book, got %+v", books[0])
	}
}

func TestStatsScopesToCurrentUser(t *testing.T) {
	setupDashboardHandlerTestDB(t)

	rec := httptest.NewRecorder()
	GetStatsHandler(rec, requestWithUser("/api/stats", &AppUser{ID: 2}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var stats map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats["total_books"].(float64) != 1 || stats["reading"].(float64) != 0 || stats["finished"].(float64) != 1 {
		t.Fatalf("unexpected scoped stats counts: %+v", stats)
	}
	if stats["total_authors"].(float64) != 1 || stats["total_tags"].(float64) != 1 || stats["total_genres"].(float64) != 1 {
		t.Fatalf("unexpected scoped metadata totals: %+v", stats)
	}
	if _, ok := stats["tag_distribution"].([]interface{}); !ok {
		t.Fatalf("missing tag_distribution alias: %+v", stats)
	}
}

func TestContinueReadingIncludesFirstPageCheckpoint(t *testing.T) {
	tests := []struct {
		name       string
		checkpoint string
		want       bool
	}{
		{"comic first page", "page = 1", true},
		{"text start checkpoint", "standard_updated_at_ms = 1000", true},
		{"legacy text locator", "cfi = 'epubcfi(/6/2)'", true},
		{"positive percentage", "percent = 1", true},
		{"speed only with standard resume target", "speed_reader_percent = 25", false},
		{"resume target without checkpoint", "percent = 0", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupDashboardHandlerTestDB(t)
			mustExec(t, `UPDATE reading_progress SET file_id = 1, percent = 0, page = NULL, cfi = NULL, standard_updated_at_ms = 0 WHERE book_id = 1`)
			mustExec(t, `UPDATE reading_progress SET `+test.checkpoint+` WHERE book_id = 1`)
			recorder := httptest.NewRecorder()
			getBooksHandler(recorder, requestWithUser("/api/books?status=reading&standard_progress=true&sort=last_read&sort_dir=desc&include_total=false", &AppUser{ID: 1}))
			if recorder.Code != http.StatusOK {
				t.Fatalf("list status %d: %s", recorder.Code, recorder.Body.String())
			}
			var response struct {
				Books []dashboardBookResponse `json:"books"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, book := range response.Books {
				if book.ID == 1 {
					found = true
				}
			}
			if found != test.want {
				t.Fatalf("first page included = %v, want %v", found, test.want)
			}
		})
	}
}
