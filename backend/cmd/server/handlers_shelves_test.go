package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cryptorum/internal/db"

	"github.com/go-chi/chi/v5"
)

func setupShelfHandlerTestDB(t *testing.T) {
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
		VALUES (1, 'Main', 1), (2, 'Other', 2)
	`)
	insertShelfTestBook(t, 1, 1, 1, "Active Reading", "reading", false)
	insertShelfTestBook(t, 2, 1, 1, "Missing Reading", "reading", true)
	insertShelfTestBook(t, 3, 2, 2, "Other User Reading", "reading", false)
	mustExec(t, `
		INSERT INTO shelf (id, name, icon, is_magic, rules_json, sort_by, sort_dir, owner_user_id, sort_order)
		VALUES
			(1, 'Manual', 'bookmark', 0, '', 'name', 'asc', 1, 1),
			(2, 'With Rules', 'sparkles', 1, '{"conditions":[{"field":"status","operator":"equals","value":"reading"}]}', 'added_at', 'desc', 1, 2)
	`)
	mustExec(t, `INSERT INTO book_shelf (book_id, shelf_id) VALUES (1, 1), (2, 1)`)
}

func insertShelfTestBook(t *testing.T, bookID, libraryID, ownerID int64, title, status string, missing bool) {
	t.Helper()
	mustExec(t, `
		INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id)
		VALUES (?, ?, ?, ?, ?)
	`, bookID, libraryID, bookID*100, bookID*100, ownerID)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, missing_at, owner_user_id)
		VALUES (?, ?, ?, 'epub', 123, ?, ?, ?, ?)
	`, bookID, bookID, title+".epub", title+"-hash", bookID*100, nullableMissingAt(missing), ownerID)
	mustExec(t, `
		INSERT INTO book_metadata (book_id, title, authors, tags, owner_user_id)
		VALUES (?, ?, '[]', '[]', ?)
	`, bookID, title, ownerID)
	mustExec(t, `
		INSERT INTO reading_progress (book_id, percent, status, updated_at, owner_user_id)
		VALUES (?, 0, ?, ?, ?)
	`, bookID, status, bookID*100, ownerID)
}

func nullableMissingAt(missing bool) interface{} {
	if missing {
		return int64(999)
	}
	return nil
}

func TestGetShelvesCountsActiveManualAndRuleBooks(t *testing.T) {
	setupShelfHandlerTestDB(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/shelves", nil)
	getShelvesHandler(rec, req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1})))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var shelves []ShelfResponse
	if err := json.NewDecoder(rec.Body).Decode(&shelves); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	if len(shelves) != 2 {
		t.Fatalf("expected 2 shelves, got %+v", shelves)
	}
	for _, shelf := range shelves {
		if shelf.BookCount != 1 {
			t.Fatalf("shelf %q count = %d, want 1 active in-scope book", shelf.Name, shelf.BookCount)
		}
	}
}

func TestGetShelfBooksExcludesMissingManualBooks(t *testing.T) {
	setupShelfHandlerTestDB(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/shelves/1/books", nil)
	req = requestWithShelfID(req, "1")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))

	getShelfBooksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var books []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&books); err != nil {
		t.Fatalf("decode shelf books: %v", err)
	}
	if len(books) != 1 || books[0].ID != 1 {
		t.Fatalf("books = %+v, want only active book 1", books)
	}
}

func TestHybridCollectionCombinesManualAndRulesWithDeduplication(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 4, 1, 1, "Unread Manual Extra", "unread", false)

	// Manually add book 4 (doesn't match reading rule) AND book 1 (already matches reading rule) to shelf 2
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/shelves/2/books/bulk", strings.NewReader(`{"book_ids":[1,4]}`))
	req = requestWithShelfID(req, "2")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))
	bulkAddToShelfHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk add status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Fetch shelf 2 books: should include book 4 (manual) + book 1 (deduplicated) = 2 books
	listRec := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	listReq = requestWithShelfID(listReq, "2")
	listReq = listReq.WithContext(authContextWithUser(listReq.Context(), &AppUser{ID: 1}))
	getShelfBooksHandler(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("get books status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var books []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(listRec.Body).Decode(&books); err != nil {
		t.Fatalf("decode books: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("hybrid books = %+v, want 2 deduplicated books (1 and 4)", books)
	}

	// Count in GET /api/shelves/2 should also be 2
	metaRec := httptest.NewRecorder()
	metaReq := httptest.NewRequest(http.MethodGet, "/api/shelves/2", nil)
	metaReq = requestWithShelfID(metaReq, "2")
	metaReq = metaReq.WithContext(authContextWithUser(metaReq.Context(), &AppUser{ID: 1}))
	getShelfHandler(metaRec, metaReq)
	var shelf ShelfResponse
	if err := json.NewDecoder(metaRec.Body).Decode(&shelf); err != nil {
		t.Fatalf("decode shelf: %v", err)
	}
	if shelf.BookCount != 2 {
		t.Fatalf("hybrid shelf count = %d, want 2", shelf.BookCount)
	}
}

func TestHybridCollectionExclusionsAndRestore(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 4, 1, 1, "Second Reading", "reading", false)
	insertShelfTestBook(t, 5, 1, 1, "Manual Only Unread", "unread", false)
	mustExec(t, `INSERT INTO book_shelf (book_id, shelf_id) VALUES (5, 2)`)

	user := &AppUser{ID: 1, Permissions: []string{PermissionManageLibraries}}

	// Remove book 1 (rule-matched) and book 5 (manual-only) via bulk remove
	rmRec := httptest.NewRecorder()
	rmReq := httptest.NewRequest(http.MethodDelete, "/api/shelves/2/books/bulk", strings.NewReader(`{"book_ids":[1,5]}`))
	rmReq = requestWithShelfID(rmReq, "2")
	rmReq = rmReq.WithContext(authContextWithUser(rmReq.Context(), user))
	bulkRemoveBooksFromShelfHandler(rmRec, rmReq)
	if rmRec.Code != http.StatusNoContent {
		t.Fatalf("bulk remove status = %d, want 204: %s", rmRec.Code, rmRec.Body.String())
	}

	// Only book 4 should remain in shelf 2
	booksRec := httptest.NewRecorder()
	booksReq := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	booksReq = requestWithShelfID(booksReq, "2")
	booksReq = booksReq.WithContext(authContextWithUser(booksReq.Context(), user))
	getShelfBooksHandler(booksRec, booksReq)
	var books []struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(booksRec.Body).Decode(&books)
	if len(books) != 1 || books[0].ID != 4 {
		t.Fatalf("books after remove = %+v, want only book 4", books)
	}

	// Exclusions list should contain ONLY book 1 (not manual-only book 5!)
	exRec := httptest.NewRecorder()
	exReq := httptest.NewRequest(http.MethodGet, "/api/shelves/2/exclusions", nil)
	exReq = requestWithShelfID(exReq, "2")
	exReq = exReq.WithContext(authContextWithUser(exReq.Context(), user))
	getShelfExclusionsHandler(exRec, exReq)
	if exRec.Code != http.StatusOK {
		t.Fatalf("get exclusions status = %d: %s", exRec.Code, exRec.Body.String())
	}
	var exclusions []ShelfExclusionItem
	_ = json.NewDecoder(exRec.Body).Decode(&exclusions)
	if len(exclusions) != 1 || exclusions[0].ID != 1 {
		t.Fatalf("exclusions = %+v, want only book 1", exclusions)
	}

	// Preview rules with shelf_id=2 should reflect the exclusion (1 match instead of 2)
	prevRec := httptest.NewRecorder()
	prevReq := httptest.NewRequest(http.MethodPost, "/api/shelves/preview-rules", strings.NewReader(`{"shelf_id":2,"rules_json":"{\"conditions\":[{\"field\":\"status\",\"operator\":\"equals\",\"value\":\"reading\"}]}"}`))
	prevReq = prevReq.WithContext(authContextWithUser(prevReq.Context(), user))
	previewShelfRulesHandler(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prevResp struct {
		MatchingCount int64 `json:"matching_count"`
	}
	_ = json.NewDecoder(prevRec.Body).Decode(&prevResp)
	if prevResp.MatchingCount != 1 {
		t.Fatalf("preview matching_count = %d, want 1 (respecting exclusion)", prevResp.MatchingCount)
	}

	// Restore single exclusion for book 1
	restoreRec := httptest.NewRecorder()
	restoreReq := httptest.NewRequest(http.MethodDelete, "/api/shelves/2/exclusions/1", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("shelfID", "2")
	routeCtx.URLParams.Add("bookID", "1")
	restoreReq = restoreReq.WithContext(context.WithValue(authContextWithUser(restoreReq.Context(), user), chi.RouteCtxKey, routeCtx))
	removeShelfExclusionHandler(restoreRec, restoreReq)
	if restoreRec.Code != http.StatusNoContent {
		t.Fatalf("restore exclusion status = %d, want 204", restoreRec.Code)
	}

	// Both book 1 and book 4 should now appear again
	booksRec2 := httptest.NewRecorder()
	booksReq2 := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	booksReq2 = requestWithShelfID(booksReq2, "2")
	booksReq2 = booksReq2.WithContext(authContextWithUser(booksReq2.Context(), user))
	getShelfBooksHandler(booksRec2, booksReq2)
	books = nil
	_ = json.NewDecoder(booksRec2.Body).Decode(&books)
	if len(books) != 2 {
		t.Fatalf("books after restore = %+v, want 2", books)
	}
}

func TestConvertShelfRulesToManualSnapshotsNonExcludedBooks(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 4, 1, 1, "Second Reading", "reading", false)
	insertShelfTestBook(t, 5, 1, 1, "Manual Unread", "unread", false)
	mustExec(t, `INSERT INTO book_shelf (book_id, shelf_id) VALUES (5, 2)`)
	mustExec(t, `INSERT INTO book_shelf_exclusion (book_id, shelf_id, created_at) VALUES (1, 2, 100)`)

	user := &AppUser{ID: 1, Permissions: []string{PermissionManageLibraries}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/shelves/2/convert-to-manual", strings.NewReader(`{}`))
	req = requestWithShelfID(req, "2")
	req = req.WithContext(authContextWithUser(req.Context(), user))
	convertShelfRulesToManualHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("convert status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Shelf 2 should now have no rules, is_magic = 0, no exclusions, and manual books 4 & 5 (NOT excluded book 1)
	var isMagic int
	var rulesJSON string
	if err := appDB.QueryRow(`SELECT is_magic, COALESCE(rules_json, '') FROM shelf WHERE id = 2`).Scan(&isMagic, &rulesJSON); err != nil {
		t.Fatalf("query shelf: %v", err)
	}
	if isMagic != 0 || rulesJSON != "" {
		t.Fatalf("after convert: is_magic=%d rules_json=%q, want 0 and empty", isMagic, rulesJSON)
	}
	var exclCount int
	_ = appDB.QueryRow(`SELECT COUNT(*) FROM book_shelf_exclusion WHERE shelf_id = 2`).Scan(&exclCount)
	if exclCount != 0 {
		t.Fatalf("exclusions remaining = %d, want 0", exclCount)
	}

	booksRec := httptest.NewRecorder()
	booksReq := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	booksReq = requestWithShelfID(booksReq, "2")
	booksReq = booksReq.WithContext(authContextWithUser(booksReq.Context(), user))
	getShelfBooksHandler(booksRec, booksReq)
	var books []struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(booksRec.Body).Decode(&books)
	if len(books) != 2 {
		t.Fatalf("converted manual books = %+v, want 2 (books 4 and 5)", books)
	}
	for _, b := range books {
		if b.ID == 1 {
			t.Fatalf("excluded book 1 should not have been snapshotted into manual collection")
		}
	}
}

func TestBulkAddByFilterExcludesMissingBooks(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 5, 1, 1, "Missing Not On Shelf", "reading", true)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/shelves/1/books/bulk-by-filter", strings.NewReader(`{"status":["reading"]}`))
	req = requestWithShelfID(req, "1")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))

	bulkAddToShelfByFilterHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var linked int
	if err := appDB.QueryRow(`SELECT COUNT(*) FROM book_shelf WHERE shelf_id = 1 AND book_id = 5`).Scan(&linked); err != nil {
		t.Fatalf("query missing book shelf link: %v", err)
	}
	if linked != 0 {
		t.Fatalf("missing book links = %d, want 0", linked)
	}
}

func TestGetRuleShelfBooksUsesShelfSort(t *testing.T) {
	setupShelfHandlerTestDB(t)
	insertShelfTestBook(t, 4, 1, 1, "Newest Reading", "reading", false)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	req = requestWithShelfID(req, "2")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))

	getShelfBooksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var books []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&books); err != nil {
		t.Fatalf("decode shelf books: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("books = %+v, want 2 matching books", books)
	}
	if books[0].ID != 4 || books[1].ID != 1 {
		t.Fatalf("book order = %+v, want newest added first", books)
	}
}

func TestRuleShelfUnsupportedRulesMatchNoBooks(t *testing.T) {
	setupShelfHandlerTestDB(t)
	mustExec(t, `
		UPDATE shelf
		SET rules_json = '{"conditions":[{"field":"added_at","operator":"between","value":{"from":"2024-01-01","to":"2024-12-31"}}]}'
		WHERE id = 2
	`)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/shelves/2/books", nil)
	req = requestWithShelfID(req, "2")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1}))

	getShelfBooksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var books []struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&books); err != nil {
		t.Fatalf("decode shelf books: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("books = %+v, want no matches for unsupported rules", books)
	}
}

func TestUpdateShelfOrderPersistsOwnedShelves(t *testing.T) {
	setupShelfHandlerTestDB(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/shelves/order", strings.NewReader(`{"shelf_ids":[2,1]}`))
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{
		ID:          1,
		Permissions: []string{PermissionManageLibraries},
	}))

	updateShelfOrderHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var first, second int64
	if err := appDB.QueryRow(`SELECT sort_order FROM shelf WHERE id = 2`).Scan(&first); err != nil {
		t.Fatalf("query first shelf order: %v", err)
	}
	if err := appDB.QueryRow(`SELECT sort_order FROM shelf WHERE id = 1`).Scan(&second); err != nil {
		t.Fatalf("query second shelf order: %v", err)
	}
	if first != 1 || second != 2 {
		t.Fatalf("orders = shelf2:%d shelf1:%d, want 1 and 2", first, second)
	}
}

func requestWithShelfID(req *http.Request, shelfID string) *http.Request {
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("shelfID", shelfID)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}
