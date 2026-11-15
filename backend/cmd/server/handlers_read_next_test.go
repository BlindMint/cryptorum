package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func addReadNextVolume(t *testing.T, id int64, library int64, series string, number float64, status string, updated int64) {
	t.Helper()
	insertDashboardBook(t, id, library, 1, series+" volume", `[]`, `[]`, status, updated)
	mustExec(t, `UPDATE book_metadata SET series = ?, series_number = ? WHERE book_id = ?`, series, number, id)
	percent := 0
	if status == "finished" {
		percent = 100
	}
	mustExec(t, `UPDATE reading_progress SET percent = ?, file_id = ? WHERE book_id = ?`, percent, id, id)
}

func fetchReadNext(t *testing.T, path string) readNextResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	getReadNextHandler(rec, requestWithUser(path, &AppUser{ID: 1}))
	if rec.Code != http.StatusOK {
		t.Fatalf("read next status %d: %s", rec.Code, rec.Body.String())
	}
	var response readNextResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestReadNextProgression(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	addReadNextVolume(t, 10, 1, "Example", 1, "finished", 1000)
	addReadNextVolume(t, 11, 1, "Example", 2, "unread", 0)
	addReadNextVolume(t, 12, 1, "Example", 3, "unread", 0)
	first := fetchReadNext(t, "/api/dashboard/read-next")
	if len(first.Books) != 1 || first.Books[0].ID != 11 || first.Books[0].AfterID != 10 {
		t.Fatalf("first suggestion: %+v", first)
	}
	mustExec(t, `UPDATE reading_progress SET status = 'reading', percent = 25 WHERE book_id = 11`)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
		t.Fatalf("suggested during reading: %+v", got)
	}
	// Mark Read is authoritative even if a legacy checkpoint still says 25%.
	mustExec(t, `UPDATE reading_progress SET status = 'finished', updated_at = 2000 WHERE book_id = 11`)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 1 || got.Books[0].ID != 12 {
		t.Fatalf("did not advance: %+v", got)
	}
	mustExec(t, `UPDATE reading_progress SET status = 'finished' WHERE book_id = 12`)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
		t.Fatalf("finished series: %+v", got)
	}
}

func TestReadNextSeriesWithVolumeZero(t *testing.T) {
	tests := []struct {
		name       string
		zeroStatus string
	}{
		{"completed prequel", "finished"},
		{"unread prequel", "unread"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupDashboardHandlerTestDB(t)
			addReadNextVolume(t, 10, 1, "Jujutsu Kaisen", 0, test.zeroStatus, 1000)
			addReadNextVolume(t, 17, 1, "Jujutsu Kaisen", 7, "finished", 2000)
			addReadNextVolume(t, 18, 1, "Jujutsu Kaisen", 8, "unread", 0)
			addReadNextVolume(t, 19, 1, "Jujutsu Kaisen", 9, "unread", 0)
			if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 1 || got.Books[0].ID != 18 || got.Books[0].AfterID != 17 {
				t.Fatalf("volume zero blocked successor: %+v", got)
			}
			mustExec(t, `UPDATE reading_progress SET status = 'reading', percent = 25 WHERE book_id = 18`)
			if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
				t.Fatalf("suggested while next volume in progress: %+v", got)
			}
			mustExec(t, `UPDATE reading_progress SET status = 'finished', percent = 100 WHERE book_id = 18`)
			if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 1 || got.Books[0].ID != 19 {
				t.Fatalf("did not advance after completion: %+v", got)
			}
			mustExec(t, `UPDATE book_metadata SET series_number = NULL WHERE book_id = 10`)
			if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
				t.Fatalf("missing metadata should remain ambiguous: %+v", got)
			}
		})
	}
}

func TestReadNextVolumeZeroCanAnchorRecommendation(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	addReadNextVolume(t, 10, 1, "Example", 0, "finished", 1000)
	addReadNextVolume(t, 11, 1, "Example", 1, "unread", 0)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 1 || got.Books[0].ID != 11 || got.Books[0].AfterID != 10 {
		t.Fatalf("completed volume zero did not anchor recommendation: %+v", got)
	}
}

func TestReadNextCatalogBoundaries(t *testing.T) {
	tests := []struct {
		name   string
		update string
	}{
		{"numbering gap", `UPDATE book_metadata SET series_number = 3 WHERE book_id = 11`},
		{"missing file", `UPDATE book_file SET missing_at = 100 WHERE book_id = 11`},
		{"excluded library", `UPDATE library SET exclude_from_suggestions = 1 WHERE id = 1`},
		{"speed reader in progress", `UPDATE reading_progress SET speed_reader_percent = 25 WHERE book_id = 11`},
		{"progress without reading status", `UPDATE reading_progress SET percent = 25 WHERE book_id = 11`},
		{"unknown numbering", `UPDATE book_metadata SET series_number = NULL WHERE book_id = 11`},
		{"different series", `UPDATE book_metadata SET series = 'Another' WHERE book_id = 11`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupDashboardHandlerTestDB(t)
			addReadNextVolume(t, 10, 1, "Example", 1, "finished", 1000)
			addReadNextVolume(t, 11, 1, "Example", 2, "unread", 0)
			mustExec(t, test.update)
			if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
				t.Fatalf("unexpected suggestion: %+v", got)
			}
		})
	}
}

func TestReadNextDismissRestoreAndLimit(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	for i, name := range []string{"Older", "Newer"} {
		addReadNextVolume(t, int64(10+i*2), 1, name, 1, "finished", int64(1000+i))
		addReadNextVolume(t, int64(11+i*2), 1, name, 2, "unread", 0)
	}
	if got := fetchReadNext(t, "/api/dashboard/read-next?limit=1"); len(got.Books) != 1 || got.Books[0].ID != 13 || !got.HasMore {
		t.Fatalf("limit/order: %+v", got)
	}
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/api/dashboard/read-next/dismiss", strings.NewReader(`{"book_id":13}`))
		req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))
		rec := httptest.NewRecorder()
		dismissReadNextHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("dismiss %d: %s", rec.Code, rec.Body.String())
		}
	}
	got := fetchReadNext(t, "/api/dashboard/read-next")
	if len(got.Books) != 1 || got.Books[0].ID != 11 || got.DismissedCount != 1 {
		t.Fatalf("dismiss: %+v", got)
	}
	var status string
	_ = appDB.QueryRow(`SELECT status FROM reading_progress WHERE book_id = 13`).Scan(&status)
	if status != "unread" {
		t.Fatalf("dismiss changed progress: %q", status)
	}
	rec := httptest.NewRecorder()
	restoreReadNextHandler(rec, requestWithUser("/api/dashboard/read-next/dismissals", &AppUser{ID: 1}))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d", rec.Code)
	}
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 2 || got.DismissedCount != 0 {
		t.Fatalf("restore: %+v", got)
	}
}

func TestReadNextUsesCurrentReadersProgressAndDismissals(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	addReadNextVolume(t, 10, 1, "Shared", 1, "finished", 1000)
	addReadNextVolume(t, 11, 1, "Shared", 2, "unread", 0)
	rec := httptest.NewRecorder()
	getReadNextHandler(rec, requestWithUser("/api/dashboard/read-next", &AppUser{ID: 2}))
	var response readNextResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || len(response.Books) != 0 {
		t.Fatalf("another reader's completion leaked: %s", rec.Body.String())
	}
	mustExec(t, `INSERT INTO read_next_dismissal (book_id, owner_user_id) VALUES (11, 2)`)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 1 || got.DismissedCount != 0 {
		t.Fatalf("another reader's dismissal leaked: %+v", got)
	}
	for _, payload := range []string{`{`, `{"book_id":0}`, `{"book_id":999999}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/dashboard/read-next/dismiss", strings.NewReader(payload))
		req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))
		rec := httptest.NewRecorder()
		dismissReadNextHandler(rec, req)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("invalid dismissal %s: %d", payload, rec.Code)
		}
	}
}

func TestStartedFirstPageMovesFromReadNextToContinueReading(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	addReadNextVolume(t, 10, 1, "First page series", 7, "finished", 1000)
	addReadNextVolume(t, 11, 1, "First page series", 8, "reading", 2000)
	addReadNextVolume(t, 12, 1, "First page series", 9, "unread", 0)
	mustExec(t, `UPDATE reading_progress SET percent = 0, page = 1, standard_updated_at_ms = 2000000 WHERE book_id = 11`)
	if got := fetchReadNext(t, "/api/dashboard/read-next"); len(got.Books) != 0 {
		t.Fatalf("started series should not recommend another volume: %+v", got)
	}
	recorder := httptest.NewRecorder()
	getBooksHandler(recorder, requestWithUser("/api/books?status=reading&standard_progress=true&include_total=false", &AppUser{ID: 1}))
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
		if book.ID == 11 {
			found = true
			if book.Percent != 0 {
				t.Fatalf("invented progress: %v", book.Percent)
			}
		}
	}
	if !found {
		t.Fatal("first-page comic missing from Continue Reading")
	}
}
