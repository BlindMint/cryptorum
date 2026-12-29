package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cryptorum/internal/db"

	"github.com/go-chi/chi/v5"
)

func TestWave5SearchSortRelevanceAndDescendingSeries(t *testing.T) {
	items := []scoredBookSearchResult{
		{result: SearchResult{ID: 1, Title: "Alpha", Series: "Alpha Series", SeriesNumber: 1}, score: 50},
		{result: SearchResult{ID: 2, Title: "Beta", Series: "Beta Series", SeriesNumber: 2}, score: 100},
		{result: SearchResult{ID: 3, Title: "Beta One", Series: "Beta Series", SeriesNumber: 1}, score: 75},
	}

	descRel := append([]scoredBookSearchResult(nil), items...)
	sortScoredBookSearchResults(descRel, "relevance", "desc")
	if descRel[0].result.ID != 2 || descRel[1].result.ID != 3 || descRel[2].result.ID != 1 {
		t.Fatalf("relevance desc order = [%d, %d, %d], want [2, 3, 1]", descRel[0].result.ID, descRel[1].result.ID, descRel[2].result.ID)
	}

	ascRel := append([]scoredBookSearchResult(nil), items...)
	sortScoredBookSearchResults(ascRel, "relevance", "asc")
	if ascRel[0].result.ID != 1 || ascRel[1].result.ID != 3 || ascRel[2].result.ID != 2 {
		t.Fatalf("relevance asc order = [%d, %d, %d], want [1, 3, 2]", ascRel[0].result.ID, ascRel[1].result.ID, ascRel[2].result.ID)
	}

	descSeries := append([]scoredBookSearchResult(nil), items...)
	sortScoredBookSearchResults(descSeries, "series", "desc")
	if descSeries[0].result.ID != 2 || descSeries[1].result.ID != 3 || descSeries[2].result.ID != 1 {
		t.Fatalf("series desc order = [%d, %d, %d], want [2, 3, 1]", descSeries[0].result.ID, descSeries[1].result.ID, descSeries[2].result.ID)
	}
}

func TestWave5SmartShelfValidationAndResilience(t *testing.T) {
	setupShelfHandlerTestDB(t)

	// Invalid rules_json on create must fail with 400
	createBody := bytes.NewBufferString(`{"name":"Broken Smart","is_magic":true,"rules_json":"{not-json"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/shelves", createBody)
	createReq = createReq.WithContext(authContextWithUser(createReq.Context(), &AppUser{ID: 1, IsAdmin: true}))
	createRec := httptest.NewRecorder()
	createShelfHandler(createRec, createReq)
	if createRec.Code != http.StatusBadRequest {
		t.Fatalf("create invalid smart shelf status = %d, want 400: %s", createRec.Code, createRec.Body.String())
	}

	// Legacy malformed rules_json row in DB must not break GET /api/shelves
	mustExec(t, `
		INSERT INTO shelf (id, name, icon, is_magic, rules_json, sort_by, sort_dir, owner_user_id, sort_order)
		VALUES (99, 'Legacy Corrupt', 'sparkles', 1, '{bad-json', 'title', 'asc', 1, 99)
	`)
	listReq := httptest.NewRequest(http.MethodGet, "/api/shelves", nil)
	listReq = listReq.WithContext(authContextWithUser(listReq.Context(), &AppUser{ID: 1, IsAdmin: true}))
	listRec := httptest.NewRecorder()
	getShelvesHandler(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("getShelvesHandler with corrupt row status = %d, want 200: %s", listRec.Code, listRec.Body.String())
	}
	var shelves []ShelfResponse
	if err := json.NewDecoder(listRec.Body).Decode(&shelves); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	foundCorrupt := false
	for _, s := range shelves {
		if s.ID == 99 {
			foundCorrupt = true
			if s.BookCount != 0 {
				t.Fatalf("corrupt smart shelf book count = %d, want 0", s.BookCount)
			}
		}
	}
	if !foundCorrupt {
		t.Fatalf("expected corrupt shelf 99 in response")
	}
}

func TestWave5SmartShelfEscapesLikeWildcards(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 10, 1, 1, "Exact Percent Book", "unread", false)
	insertShelfTestBook(t, 11, 1, 1, "Wildcard False Match", "unread", false)
	mustExec(t, `UPDATE book_metadata SET publisher = '100% Press' WHERE book_id = 10`)
	mustExec(t, `UPDATE book_metadata SET publisher = '1000 Press' WHERE book_id = 11`)

	mustExec(t, `
		INSERT INTO shelf (id, name, icon, is_magic, rules_json, sort_by, sort_dir, owner_user_id, sort_order)
		VALUES (50, 'Percent Match', 'sparkles', 1, '{"conditions":[{"field":"publisher","operator":"contains","value":"100%"}]}', 'title', 'asc', 1, 50)
	`)

	req := httptest.NewRequest(http.MethodGet, "/api/shelves/50/books", nil)
	req = requestWithShelfID(req, "50")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	rec := httptest.NewRecorder()
	getShelfBooksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var books []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&books); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(books) != 1 || books[0].ID != 10 {
		t.Fatalf("books = %+v, want only book 10 matching literal '100%%'", books)
	}
}

func TestWave5SimilarBooksAuthAndAuthorBucketPriority(t *testing.T) {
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

	mustExec(t, `INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Lib1', 2), (2, 'Lib2', 3)`)

	insertBook := func(id, libID, ownerID int64, title, authors, tags string, missing bool) {
		mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (?, ?, 100, 100, ?)`, id, libID, ownerID)
		mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, missing_at, owner_user_id) VALUES (?, ?, ?, 'epub', 100, ?, 100, ?, ?)`,
			id, id, title+".epub", title+"-hash", nullableMissingAt(missing), ownerID)
		mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, tags, owner_user_id) VALUES (?, ?, ?, ?, ?)`,
			id, title, authors, tags, ownerID)
	}

	insertBook(1, 1, 2, "Source Book", `["Ursula K. Le Guin"]`, `["SciFi"]`, false)
	insertBook(2, 1, 2, "Same Author Book", `["Ursula K. Le Guin"]`, `["Fantasy"]`, false)
	insertBook(3, 1, 2, "Same Tag Book", `["Other Writer"]`, `["SciFi"]`, false)
	insertBook(4, 1, 2, "Missing Author Book", `["Ursula K. Le Guin"]`, `["SciFi"]`, true)
	insertBook(5, 2, 3, "Private User Book", `["Ursula K. Le Guin"]`, `["SciFi"]`, false)

	// Non-owner without access to book 5 must get 403
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("bookID", "5")
	deniedReq := httptest.NewRequest(http.MethodGet, "/api/books/5/similar", nil)
	deniedReq = deniedReq.WithContext(context.WithValue(authContextWithUser(deniedReq.Context(), &AppUser{ID: 2}), chi.RouteCtxKey, rctx))
	deniedRec := httptest.NewRecorder()
	getSimilarBooksHandler(deniedRec, deniedReq)
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("denied status = %d, want 403", deniedRec.Code)
	}

	// Owner requesting book 1 similar books: should get Same Author (2) before Same Tag (3), and exclude missing (4) and other-user (5)
	rctx1 := chi.NewRouteContext()
	rctx1.URLParams.Add("bookID", "1")
	req := httptest.NewRequest(http.MethodGet, "/api/books/1/similar?limit=6", nil)
	req = req.WithContext(context.WithValue(authContextWithUser(req.Context(), &AppUser{ID: 2}), chi.RouteCtxKey, rctx1))
	rec := httptest.NewRecorder()
	getSimilarBooksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var similar []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&similar); err != nil {
		t.Fatalf("decode similar: %v", err)
	}
	if len(similar) != 2 || similar[0].ID != 2 || similar[1].ID != 3 {
		t.Fatalf("similar = %+v, want [2 (author), 3 (tag)]", similar)
	}
}

func TestWave5UpdateBookStatusRefreshesUpdatedAt(t *testing.T) {
	setupShelfHandlerTestDB(t)
	// Book 1 starts with updated_at = 100
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("bookID", "1")
	req := httptest.NewRequest(http.MethodPatch, "/api/books/1/status", bytes.NewBufferString(`{"status":"finished"}`))
	req = req.WithContext(context.WithValue(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	updateBookStatusHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var updatedAt int64
	if err := appDB.QueryRow(`SELECT updated_at FROM reading_progress WHERE book_id = 1 AND owner_user_id = 1`).Scan(&updatedAt); err != nil {
		t.Fatalf("query updated_at: %v", err)
	}
	if updatedAt <= 100 {
		t.Fatalf("updated_at = %d, expected refresh to current timestamp", updatedAt)
	}
}

func TestWave5StatsStreakResetsWhenStaleAndCountsDistinctFormats(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)

	// Add a book with cbt and another with opus to verify format buckets
	mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (20, 1, 100, 100, 1), (21, 1, 100, 100, 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (20, 20, 'comic.cbt', 'cbt', 100, 'h20', 100, 1), (21, 21, 'audio.opus', 'opus', 100, 'h21', 100, 1)`)

	// Insert a session 5 days ago — streak must be 0
	fiveDaysAgo := time.Now().AddDate(0, 0, -5).Unix()
	mustExec(t, `
		INSERT INTO reading_session (book_id, started_at, ended_at, owner_user_id, activity_tracked, active_seconds)
		VALUES (1, ?, ?, 1, 1, 600)
	`, fiveDaysAgo, fiveDaysAgo+600)

	statsResponseCache.Lock()
	statsResponseCache.entries = make(map[string]cachedStatsResponse)
	statsResponseCache.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	GetStatsHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		CurrentReadingStreak int64 `json:"current_reading_streak"`
		BooksByFormat        struct {
			CBX   int64 `json:"cbx"`
			Audio int64 `json:"audio"`
		} `json:"books_by_format"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if resp.CurrentReadingStreak != 0 {
		t.Fatalf("current_reading_streak = %d, want 0 for stale 5-day-old session", resp.CurrentReadingStreak)
	}
	if resp.BooksByFormat.CBX != 1 {
		t.Fatalf("books_by_format.cbx = %d, want 1 for .cbt book", resp.BooksByFormat.CBX)
	}
	if resp.BooksByFormat.Audio != 1 {
		t.Fatalf("books_by_format.audio = %d, want 1 for .opus book", resp.BooksByFormat.Audio)
	}
}

func TestWave5LoadOPDSBookFilesBatch(t *testing.T) {
	setupShelfHandlerTestDB(t)
	filesByBook, err := loadOPDSBookFilesBatch([]int64{1, 2, 3})
	if err != nil {
		t.Fatalf("loadOPDSBookFilesBatch error: %v", err)
	}
	if len(filesByBook[1]) != 1 || len(filesByBook[3]) != 1 {
		t.Fatalf("unexpected files map: %+v", filesByBook)
	}
	if len(filesByBook[2]) != 0 {
		t.Fatalf("expected missing file for book 2 to be excluded, got %+v", filesByBook[2])
	}
}

func TestFetchBookDetailSetsOpenedTrueWhenProgressExists(t *testing.T) {
	setupShelfHandlerTestDB(t)
	mustExec(t, `UPDATE reading_progress SET percent = 42.5, file_id = 1 WHERE book_id = 1 AND owner_user_id = 1`)

	detail, err := fetchBookDetail(1, &AppUser{ID: 1, IsAdmin: true})
	if err != nil {
		t.Fatalf("fetchBookDetail error: %v", err)
	}
	if !detail.Opened {
		t.Fatalf("detail.Opened = false, want true when reading_progress row exists")
	}
	if detail.Percent != 42.5 {
		t.Fatalf("detail.Percent = %v, want 42.5", detail.Percent)
	}
	if detail.ResumeFileID != 1 {
		t.Fatalf("detail.ResumeFileID = %d, want 1", detail.ResumeFileID)
	}
}
