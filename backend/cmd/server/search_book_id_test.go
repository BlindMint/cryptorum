package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	appdb "cryptorum/internal/db"
)

func TestParseBookIDQuery(t *testing.T) {
	tests := []struct {
		raw          string
		wantOK       bool
		wantID       int64
		wantExplicit bool
	}{
		{raw: "10936", wantOK: true, wantID: 10936, wantExplicit: false},
		{raw: "7", wantOK: true, wantID: 7, wantExplicit: false},
		{raw: "#10936", wantOK: true, wantID: 10936, wantExplicit: true},
		{raw: "# 42", wantOK: true, wantID: 42, wantExplicit: true},
		{raw: "id:10936", wantOK: true, wantID: 10936, wantExplicit: true},
		{raw: "ID: 10936", wantOK: true, wantID: 10936, wantExplicit: true},
		{raw: "book:10936", wantOK: true, wantID: 10936, wantExplicit: true},
		{raw: "0", wantOK: false},
		{raw: "#0", wantOK: false},
		{raw: "-5", wantOK: false},
		{raw: "1984 Orwell", wantOK: false},
		{raw: "id:abc", wantOK: false},
		{raw: "", wantOK: false},
	}

	for _, tt := range tests {
		got := parseBookIDQuery(tt.raw)
		if got.OK != tt.wantOK || got.ID != tt.wantID || got.Explicit != tt.wantExplicit {
			t.Errorf("parseBookIDQuery(%q) = %+v, want {ID:%d Explicit:%v OK:%v}",
				tt.raw, got, tt.wantID, tt.wantExplicit, tt.wantOK)
		}
	}
}

func setupBookIDSearchTestDB(t *testing.T) *AppUser {
	t.Helper()
	dbConn, err := appdb.New(t.TempDir())
	if err != nil {
		t.Fatalf("appdb.New: %v", err)
	}
	prevDB := appDB
	appDB = dbConn
	t.Cleanup(func() {
		appDB = prevDB
		_ = dbConn.Close()
	})

	if _, err := dbConn.Exec(`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Books', 1)`); err != nil {
		t.Fatalf("insert library: %v", err)
	}

	type seedBook struct {
		id        int64
		title     string
		authors   string
		series    string
		seriesNum float64
		publisher string
		genres    string
		filePath  string
	}
	seeds := []seedBook{
		{id: 7, title: "Short ID Volume", authors: `["Ada Lovelace"]`, series: "", seriesNum: 0, publisher: "Press", genres: `["History"]`, filePath: "/books/short.epub"},
		{id: 1984, title: "Random Novel By Kent", authors: `["Steven Kent"]`, series: "", seriesNum: 0, publisher: "Crown", genres: `["History"]`, filePath: "/books/random.epub"},
		{id: 5000, title: "1984", authors: `["George Orwell"]`, series: "", seriesNum: 0, publisher: "Secker", genres: `["Dystopia"]`, filePath: "/books/1984.epub"},
		{id: 10936, title: "The Ultimate History of Video Games", authors: `["Steven Kent"]`, series: "Video Game History", seriesNum: 1, publisher: "Crown", genres: `["Gaming"]`, filePath: "/books/uhvg1.epub"},
		{id: 10937, title: "The Ultimate History of Video Games Vol 2", authors: `["Steven Kent"]`, series: "Video Game History", seriesNum: 2, publisher: "Crown", genres: `["Gaming"]`, filePath: "/books/uhvg2.epub"},
		{id: 10938, title: "The Making of Doom 3", authors: `["Steven Kent"]`, series: "", seriesNum: 0, publisher: "McGraw-Hill", genres: `["Gaming"]`, filePath: "/books/doom3.epub"},
		{id: 10939, title: "Unrelated Gaming Book", authors: `["Someone Else"]`, series: "Other Series", seriesNum: 1, publisher: "Crown", genres: `["Gaming"]`, filePath: "/books/other.epub"},
	}

	for _, s := range seeds {
		if _, err := dbConn.Exec(`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (?, 1, 100, 100, 1)`, s.id); err != nil {
			t.Fatalf("insert book %d: %v", s.id, err)
		}
		if _, err := dbConn.Exec(`
			INSERT INTO book_metadata (book_id, title, authors, series, series_number, publisher, genres, owner_user_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1)
		`, s.id, s.title, s.authors, s.series, s.seriesNum, s.publisher, s.genres); err != nil {
			t.Fatalf("insert metadata %d: %v", s.id, err)
		}
		if _, err := dbConn.Exec(`
			INSERT INTO book_file (book_id, path, format, size, hash, hash_algorithm, last_modified, owner_user_id)
			VALUES (?, ?, 'epub', 1024, ?, 'sha256', 100, 1)
		`, s.id, s.filePath, "hash-"+s.filePath); err != nil {
			t.Fatalf("insert file %d: %v", s.id, err)
		}
	}

	return &AppUser{ID: 1, Username: "admin", IsAdmin: true}
}

func TestSearchBooksByIDAndRelatedGuardrails(t *testing.T) {
	user := setupBookIDSearchTestDB(t)

	t.Run("bare book ID with no text matches returns exact book then series then author only", func(t *testing.T) {
		page, err := searchBooks("10936", "", user, BookSearchFilters{}, 0, 50)
		if err != nil {
			t.Fatalf("searchBooks(10936): %v", err)
		}
		gotIDs := make([]int64, len(page.Results))
		for i, r := range page.Results {
			gotIDs[i] = r.ID
		}
		// Exact (#10936), same series (#10937), same author (#10938, #1984); NOT #10939 (same publisher/genre only).
		if len(gotIDs) != 4 || gotIDs[0] != 10936 || gotIDs[1] != 10937 {
			t.Fatalf("unexpected results for 10936: got IDs %v", gotIDs)
		}
		for _, id := range gotIDs {
			if id == 10939 {
				t.Fatalf("unrelated same-publisher/genre book #10939 should not be included: %v", gotIDs)
			}
		}
	})

	t.Run("bare numeric title search does not dump unrelated books by exact-ID author", func(t *testing.T) {
		page, err := searchBooks("1984", "", user, BookSearchFilters{}, 0, 50)
		if err != nil {
			t.Fatalf("searchBooks(1984): %v", err)
		}
		gotIDs := make(map[int64]bool, len(page.Results))
		for _, r := range page.Results {
			gotIDs[r.ID] = true
		}
		if !gotIDs[1984] || !gotIDs[5000] {
			t.Fatalf("expected both book #1984 and title '1984' (#5000), got %v", gotIDs)
		}
		if gotIDs[10936] || gotIDs[10937] || gotIDs[10938] {
			t.Fatalf("bare numeric query '1984' with text matches must not pull in related author books: %v", gotIDs)
		}
	})

	t.Run("explicit #1984 returns exact book plus related titles without title-text matches", func(t *testing.T) {
		page, err := searchBooks("#1984", "", user, BookSearchFilters{}, 0, 50)
		if err != nil {
			t.Fatalf("searchBooks(#1984): %v", err)
		}
		if len(page.Results) < 2 || page.Results[0].ID != 1984 {
			t.Fatalf("expected #1984 first with related author titles, got %+v", page.Results)
		}
		for _, r := range page.Results {
			if r.ID == 5000 {
				t.Fatalf("explicit #1984 should not include text match #5000")
			}
		}
	})

	t.Run("single-digit book ID works", func(t *testing.T) {
		page, err := searchBooks("7", "", user, BookSearchFilters{}, 0, 50)
		if err != nil {
			t.Fatalf("searchBooks(7): %v", err)
		}
		if len(page.Results) != 1 || page.Results[0].ID != 7 {
			t.Fatalf("expected single result #7, got %+v", page.Results)
		}
	})
}

func TestGetBooksHandlerExactBookIDFilter(t *testing.T) {
	user := setupBookIDSearchTestDB(t)

	fetchBookIDs := func(q string) []int64 {
		req := httptest.NewRequest(http.MethodGet, "/api/books?q="+q, nil)
		req = req.WithContext(context.WithValue(req.Context(), userContextKey, user))
		rec := httptest.NewRecorder()
		getBooksHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("getBooksHandler(%q) status = %d, body = %s", q, rec.Code, rec.Body.String())
		}
		var payload struct {
			Books []struct {
				ID int64 `json:"id"`
			} `json:"books"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		ids := make([]int64, len(payload.Books))
		for i, b := range payload.Books {
			ids[i] = b.ID
		}
		return ids
	}

	// Library filter must match ONLY exact book #10936 (no related titles, protecting bulk actions).
	ids := fetchBookIDs("10936")
	if len(ids) != 1 || ids[0] != 10936 {
		t.Fatalf("library filter q=10936 returned %v, want [10936]", ids)
	}

	// Explicit #1984 matches ONLY exact book #1984.
	ids = fetchBookIDs("%231984")
	if len(ids) != 1 || ids[0] != 1984 {
		t.Fatalf("library filter q=#1984 returned %v, want [1984]", ids)
	}

	// Bare 1984 matches exact book #1984 and title "1984" (#5000).
	ids = fetchBookIDs("1984")
	if len(ids) != 2 {
		t.Fatalf("library filter q=1984 returned %v, want 2 books (#1984 and #5000)", ids)
	}
}
