package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"cryptorum/internal/db"
)

func setupFilterOptionsTestDB(t *testing.T) {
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
		INSERT INTO library (id, name, owner_user_id)
		VALUES (1, 'Main', 1), (2, 'Other', 1)
	`)
	insertFilterOptionBook(t, 1, 1, "Offensive", `["Will Crudge"]`, `["Military"]`, `["Starfleet"]`, "epub", "unread")
	insertFilterOptionBook(t, 2, 1, "Other Offensive", `["Other Author"]`, `["Military"]`, `["Other"]`, "pdf", "reading")
	insertFilterOptionBook(t, 3, 1, "Quiet Gardening", `["Garden Writer"]`, `["Gardening"]`, `["Plants"]`, "epub", "finished")
	insertFilterOptionBook(t, 4, 2, "Offensive Elsewhere", `["Outside Author"]`, `["Military"]`, `["Elsewhere"]`, "epub", "unread")
}

func insertFilterOptionBook(t *testing.T, bookID, libraryID int64, title, authors, genres, tags, format, status string) {
	t.Helper()
	mustExec(t, `
		INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id)
		VALUES (?, ?, ?, ?, 1)
	`, bookID, libraryID, bookID*100, bookID*100)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id)
		VALUES (?, ?, ?, ?, 123, ?, ?, 1)
	`, bookID, bookID, title+"."+format, format, title+"-hash", bookID*100)
	mustExec(t, `
		INSERT INTO book_metadata (book_id, title, authors, genres, tags, owner_user_id)
		VALUES (?, ?, ?, ?, ?, 1)
	`, bookID, title, authors, genres, tags)
	mustExec(t, `
		INSERT INTO reading_progress (book_id, percent, status, updated_at, owner_user_id)
		VALUES (?, 0, ?, ?, 1)
	`, bookID, status, bookID*100)
}

func fetchFilterOptionsForTest(t *testing.T, path string) map[string][]metadataOption {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	getFilterOptionsHandler(rec, req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true})))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string][]metadataOption
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode filter options: %v", err)
	}
	return response
}

func TestFilterOptionsScopeToSearchAndLibrary(t *testing.T) {
	setupFilterOptionsTestDB(t)

	options := fetchFilterOptionsForTest(t, "/api/filter-options?library_id=1&q=offensive")
	authors := optionNames(options["authors"])
	want := []string{"Other Author", "Will Crudge"}
	if !sameStringSet(authors, want) {
		t.Fatalf("authors = %#v, want %#v", authors, want)
	}
}

func TestFilterOptionsORFiltersStayInsideSearchScope(t *testing.T) {
	setupFilterOptionsTestDB(t)

	options := fetchFilterOptionsForTest(t, "/api/filter-options?q=offensive&filter_mode=OR&tags=Plants")
	authors := optionNames(options["authors"])
	if containsString(authors, "Garden Writer") {
		t.Fatalf("OR filter escaped search scope; authors = %#v", authors)
	}
}

func TestFilterOptionsTagsIncludeLegacyGenres(t *testing.T) {
	setupFilterOptionsTestDB(t)

	options := fetchFilterOptionsForTest(t, "/api/filter-options?library_id=1")
	tags := optionNames(options["tags"])
	want := []string{"Gardening", "Military", "Other", "Plants", "Starfleet"}
	if !sameStringSet(tags, want) {
		t.Fatalf("tags = %#v, want combined tags and legacy genres %#v", tags, want)
	}
}

func TestFilterOptionsBaseScopeCanIgnoreActiveFilters(t *testing.T) {
	setupFilterOptionsTestDB(t)

	filteredOptions := fetchFilterOptionsForTest(t, "/api/filter-options?q=offensive&author=Will%20Crudge")
	filteredAuthors := optionNames(filteredOptions["authors"])
	if !sameStringSet(filteredAuthors, []string{"Will Crudge"}) {
		t.Fatalf("filtered endpoint authors = %#v, want only selected author", filteredAuthors)
	}

	baseOptions := fetchFilterOptionsForTest(t, "/api/filter-options?q=offensive")
	baseAuthors := optionNames(baseOptions["authors"])
	if !sameStringSet(baseAuthors, []string{"Outside Author", "Other Author", "Will Crudge"}) {
		t.Fatalf("base-scope authors = %#v", baseAuthors)
	}
}

func TestBookFiltersDefaultToORWithinCategoriesAndANDAcrossCategories(t *testing.T) {
	setupFilterOptionsTestDB(t)

	books := fetchBooksForTest(t, "/api/books?q=offensive&author=Will%20Crudge&author=Other%20Author&genre=Military")
	titles := bookTitles(books)
	want := []string{"Offensive", "Other Offensive"}
	if !sameStringSet(titles, want) {
		t.Fatalf("titles = %#v, want %#v", titles, want)
	}
}

func TestTagFilterMatchesLegacyGenres(t *testing.T) {
	setupFilterOptionsTestDB(t)

	books := fetchBooksForTest(t, "/api/books?q=offensive&tags=Military")
	titles := bookTitles(books)
	want := []string{"Offensive", "Other Offensive", "Offensive Elsewhere"}
	if !sameStringSet(titles, want) {
		t.Fatalf("titles = %#v, want %#v", titles, want)
	}
}

func TestTagAndGenreFiltersPreserveCommaValues(t *testing.T) {
	setupFilterOptionsTestDB(t)
	insertFilterOptionBook(t, 10, 1, "Comma Tag", `["Comma Author"]`, `[]`, `["History, Military"]`, "epub", "unread")
	insertFilterOptionBook(t, 11, 1, "Comma Genre", `["Genre Author"]`, `["Reference, Technical"]`, `[]`, "epub", "unread")
	insertFilterOptionBook(t, 12, 1, "Split Values", `["Split Author"]`, `["Reference"]`, `["History"]`, "epub", "unread")

	tagBooks := fetchBooksForTest(t, "/api/books?library_id=1&tags="+url.QueryEscape("History, Military"))
	if titles := bookTitles(tagBooks); !sameStringSet(titles, []string{"Comma Tag"}) {
		t.Fatalf("comma tag titles = %#v, want Comma Tag", titles)
	}

	genreBooks := fetchBooksForTest(t, "/api/books?library_id=1&genre="+url.QueryEscape("Reference, Technical"))
	if titles := bookTitles(genreBooks); !sameStringSet(titles, []string{"Comma Genre"}) {
		t.Fatalf("comma genre titles = %#v, want Comma Genre", titles)
	}

	options := fetchFilterOptionsForTest(t, "/api/filter-options?library_id=1&tags="+url.QueryEscape("History, Military"))
	if names := optionNames(options["authors"]); !sameStringSet(names, []string{"Comma Author"}) {
		t.Fatalf("scoped authors for comma tag = %#v, want Comma Author", names)
	}
}

func TestBulkFilterQueryPreservesCommaTagValues(t *testing.T) {
	setupFilterOptionsTestDB(t)
	insertFilterOptionBook(t, 10, 1, "Comma Tag", `["Comma Author"]`, `[]`, `["History, Military"]`, "epub", "unread")
	insertFilterOptionBook(t, 11, 1, "Split Values", `["Split Author"]`, `[]`, `["History"]`, "epub", "unread")

	query, args := buildBulkFilterQuery(&AppUser{ID: 1, IsAdmin: true}, bulkFilterRequest{
		LibraryID: "1",
		Tags:      filterList{"History, Military"},
	})
	rows, err := appDB.Query(query, args...)
	if err != nil {
		t.Fatalf("query bulk filter: %v", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}
	if len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("bulk filter ids = %#v, want [10]", ids)
	}
}

func TestBookFiltersCanRequireAllValuesWithinCategory(t *testing.T) {
	setupFilterOptionsTestDB(t)

	books := fetchBooksForTest(t, "/api/books?q=offensive&author=Will%20Crudge&author=Other%20Author&value_filter_mode=AND")
	if len(books) != 0 {
		t.Fatalf("books = %#v, want none", books)
	}
}

func TestReadingStatusAlwaysUsesORWithinItsCategory(t *testing.T) {
	setupFilterOptionsTestDB(t)

	books := fetchBooksForTest(t, "/api/books?library_id=1&status=unread&status=reading&value_filter_mode=AND")
	titles := bookTitles(books)
	want := []string{"Offensive", "Other Offensive"}
	if !sameStringSet(titles, want) {
		t.Fatalf("titles = %#v, want status union %#v", titles, want)
	}

	query, args := buildBulkFilterQuery(&AppUser{ID: 1, IsAdmin: true}, bulkFilterRequest{
		LibraryID:       "1",
		Status:          filterList{"unread", "reading"},
		ValueFilterMode: "AND",
	})
	rows, err := appDB.Query(query, args...)
	if err != nil {
		t.Fatalf("query bulk status filter: %v", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}
	slices.Sort(ids)
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("bulk filter ids = %#v, want [1 2]", ids)
	}
}

func TestPublisherAndLanguageFiltersSupportMultipleValuesAndBulkActions(t *testing.T) {
	setupFilterOptionsTestDB(t)
	mustExec(t, `UPDATE book_metadata SET publisher = 'Alpha House', language = 'en' WHERE book_id = 1`)
	mustExec(t, `UPDATE book_metadata SET publisher = 'Beta Press', language = 'fr' WHERE book_id = 2`)
	mustExec(t, `UPDATE book_metadata SET publisher = 'Gamma Books', language = 'de' WHERE book_id = 3`)

	books := fetchBooksForTest(t, "/api/books?library_id=1&publisher=Alpha%20House&publisher=Beta%20Press&language=en&language=fr")
	titles := bookTitles(books)
	want := []string{"Offensive", "Other Offensive"}
	if !sameStringSet(titles, want) {
		t.Fatalf("titles = %#v, want publisher/language unions %#v", titles, want)
	}

	query, args := buildBulkFilterQuery(&AppUser{ID: 1, IsAdmin: true}, bulkFilterRequest{
		LibraryID: "1",
		Publisher: filterList{"Alpha House", "Beta Press"},
		Language:  filterList{"en", "fr"},
	})
	rows, err := appDB.Query(query, args...)
	if err != nil {
		t.Fatalf("query bulk publisher/language filter: %v", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}
	slices.Sort(ids)
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("bulk filter ids = %#v, want [1 2]", ids)
	}
}

func TestBookAuthorFiltersMatchProblematicImportedValues(t *testing.T) {
	setupFilterOptionsTestDB(t)

	authors := []string{
		"†Ä@_",
		"©2004 Bruce R. Cordell",
		"(Imported Author",
		")Imported Author",
		"真的老狼 Zhen De Lao Lang",
	}
	for i, author := range authors {
		title := "Imported Metadata " + author
		rawAuthors, err := json.Marshal([]string{author})
		if err != nil {
			t.Fatalf("marshal authors: %v", err)
		}
		insertFilterOptionBook(t, int64(20+i), 1, title, string(rawAuthors), `[]`, `[]`, "epub", "unread")
	}

	options := fetchFilterOptionsForTest(t, "/api/filter-options?library_id=1")
	authorValues := optionValues(options["authors"])
	for _, author := range authors {
		if !containsString(authorValues, author) {
			t.Fatalf("author filter option values = %#v, want raw value %q", authorValues, author)
		}

		books := fetchBooksForTest(t, "/api/books?library_id=1&author="+url.QueryEscape(author))
		titles := bookTitles(books)
		if !sameStringSet(titles, []string{"Imported Metadata " + author}) {
			t.Fatalf("titles for author %q = %#v", author, titles)
		}
	}
}

func TestBookFiltersAcrossORStaysInsideSearchScope(t *testing.T) {
	setupFilterOptionsTestDB(t)

	books := fetchBooksForTest(t, "/api/books?q=offensive&author=Will%20Crudge&genre=Gardening&filter_mode=OR")
	titles := bookTitles(books)
	if !sameStringSet(titles, []string{"Offensive"}) {
		t.Fatalf("titles = %#v, want only Offensive", titles)
	}
}

func TestBooksReportAudioAvailabilityAcrossAllActiveFiles(t *testing.T) {
	setupFilterOptionsTestDB(t)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id)
		VALUES (10, 1, 'Offensive.mp3', 'MP3', 456, 'offensive-audio-hash', 200, 1)
	`)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, missing_at, owner_user_id)
		VALUES (11, 2, 'Other Offensive.m4b', 'm4b', 456, 'missing-audio-hash', 200, 300, 1)
	`)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/books?library_id=1", nil)
	getBooksHandler(rec, req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true})))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response struct {
		Books []struct {
			ID       int64 `json:"id"`
			HasAudio bool  `json:"has_audio"`
		} `json:"books"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode books: %v", err)
	}

	availability := make(map[int64]bool, len(response.Books))
	for _, book := range response.Books {
		availability[book.ID] = book.HasAudio
	}
	if !availability[1] {
		t.Fatal("book with an active secondary MP3 file should report has_audio=true")
	}
	if availability[2] || availability[3] {
		t.Fatalf("books without active audio should report has_audio=false; got %#v", availability)
	}
}

func fetchBooksForTest(t *testing.T, path string) []struct {
	Title string `json:"title"`
} {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	getBooksHandler(rec, req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true})))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response struct {
		Books []struct {
			Title string `json:"title"`
		} `json:"books"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode books: %v", err)
	}
	return response.Books
}

func bookTitles(books []struct {
	Title string `json:"title"`
}) []string {
	titles := make([]string, 0, len(books))
	for _, book := range books {
		titles = append(titles, book.Title)
	}
	return titles
}

func optionNames(options []metadataOption) []string {
	names := make([]string, 0, len(options))
	for _, option := range options {
		names = append(names, option.Name)
	}
	return names
}

func optionValues(options []metadataOption) []string {
	values := make([]string, 0, len(options))
	for _, option := range options {
		values = append(values, option.Value)
	}
	return values
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]int, len(left))
	for _, value := range left {
		seen[value]++
	}
	for _, value := range right {
		seen[value]--
		if seen[value] < 0 {
			return false
		}
	}
	return true
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestParseFastJSONStringArrayEquivalence(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantFast  bool
		wantError bool
	}{
		{name: "empty string", raw: "", wantFast: true},
		{name: "empty array", raw: "[]", wantFast: true},
		{name: "single ascii", raw: `["Dan Abnett"]`, wantFast: true},
		{name: "multiple with commas", raw: `["History, Military", "Sci-Fi", "Warhammer 40,000"]`, wantFast: true},
		{name: "unicode", raw: `["真的老狼 Zhen De Lao Lang", "©2004 Bruce R. Cordell"]`, wantFast: true},
		{name: "escaped quote falls back", raw: `["He said \"Hi\"", "Plain"]`, wantFast: false},
		{name: "unicode escape falls back", raw: `["Caf\u00e9"]`, wantFast: false},
		{name: "trailing comma rejected", raw: `["A",]`, wantFast: false, wantError: true},
		{name: "malformed json rejected", raw: `["unterminated`, wantFast: false, wantError: true},
		{name: "non-string array rejected", raw: `[1, 2, 3]`, wantFast: false, wantError: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, usedFast := parseFastJSONStringArray(tc.raw)
			if usedFast != tc.wantFast {
				t.Fatalf("parseFastJSONStringArray(%q) usedFast = %v, want %v", tc.raw, usedFast, tc.wantFast)
			}

			got, err := parseMetadataStringArray(tc.raw)
			if tc.wantError {
				if err == nil {
					t.Fatalf("parseMetadataStringArray(%q) expected error, got %#v", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMetadataStringArray(%q) unexpected error: %v", tc.raw, err)
			}

			if tc.raw == "" {
				if len(got) != 0 {
					t.Fatalf("got %#v, want empty", got)
				}
				return
			}
			var want []string
			if err := json.Unmarshal([]byte(tc.raw), &want); err != nil {
				t.Fatalf("json.Unmarshal(%q): %v", tc.raw, err)
			}
			if len(got) != len(want) {
				t.Fatalf("len(got) = %d (%#v), len(want) = %d (%#v)", len(got), got, len(want), want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
				}
			}
		})
	}
}

func TestFilterOptionsCacheETagAndInvalidation(t *testing.T) {
	setupFilterOptionsTestDB(t)

	doReq := func(path, ifNoneMatch string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		getFilterOptionsHandler(rec, req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true})))
		return rec
	}

	first := doReq("/api/filter-options?library_id=1", "")
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected non-empty ETag header")
	}

	// Repeat request with matching ETag returns 304 Not Modified directly from cache.
	notModified := doReq("/api/filter-options?library_id=1", etag)
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", notModified.Code)
	}

	// Mutate book metadata and bump revision (as metadata/scan handlers do).
	mustExec(t, `UPDATE book_metadata SET authors = '["Renamed Author"]' WHERE book_id = 1`)
	bumpFilterOptionsRevision()

	refreshed := doReq("/api/filter-options?library_id=1", etag)
	if refreshed.Code != http.StatusOK {
		t.Fatalf("post-mutation status = %d, want 200", refreshed.Code)
	}
	newEtag := refreshed.Header().Get("ETag")
	if newEtag == "" || newEtag == etag {
		t.Fatalf("expected new ETag after invalidation, old=%q new=%q", etag, newEtag)
	}
	var payload map[string][]metadataOption
	if err := json.NewDecoder(refreshed.Body).Decode(&payload); err != nil {
		t.Fatalf("decode refreshed payload: %v", err)
	}
	if !containsString(optionNames(payload["authors"]), "Renamed Author") {
		t.Fatalf("expected Renamed Author after invalidation, got %#v", optionNames(payload["authors"]))
	}

	// Status-filtered requests bypass cache so reading progress updates reflect immediately.
	statusBefore := doReq("/api/filter-options?library_id=1&status=reading", "")
	if statusBefore.Header().Get("ETag") != "" {
		t.Fatalf("expected status-filtered request to bypass ETag cache, got %q", statusBefore.Header().Get("ETag"))
	}
	mustExec(t, `UPDATE reading_progress SET status = 'reading' WHERE book_id = 3`)
	statusAfter := doReq("/api/filter-options?library_id=1&status=reading", "")
	var statusPayload map[string][]metadataOption
	if err := json.NewDecoder(statusAfter.Body).Decode(&statusPayload); err != nil {
		t.Fatalf("decode status payload: %v", err)
	}
	if !containsString(optionNames(statusPayload["authors"]), "Garden Writer") {
		t.Fatalf("expected live reading status update without cache bump, got %#v", optionNames(statusPayload["authors"]))
	}
}
