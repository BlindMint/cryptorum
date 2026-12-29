package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	appdb "cryptorum/internal/db"

	"github.com/go-chi/chi/v5"
)

func setupSuppressedBooksTestDB(t *testing.T) (int64, int64, int64, string) {
	t.Helper()
	tempDir := t.TempDir()
	dbConn, err := appdb.New(tempDir)
	if err != nil {
		t.Fatalf("appdb.New: %v", err)
	}
	prevDB := appDB
	appDB = dbConn
	t.Cleanup(func() {
		appDB = prevDB
		_ = dbConn.Close()
	})

	filePath := filepath.Join(tempDir, "The Founding.epub")
	if err := os.WriteFile(filePath, []byte("epub-content"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	libRes, err := dbConn.Exec(`INSERT INTO library (name, owner_user_id) VALUES ('Sci-Fi', 1)`)
	if err != nil {
		t.Fatalf("insert library: %v", err)
	}
	libID, _ := libRes.LastInsertId()

	b1Res, err := dbConn.Exec(`INSERT INTO book (library_id, added_at, last_scanned, owner_user_id) VALUES (?, 100, 100, 1)`, libID)
	if err != nil {
		t.Fatalf("insert book 1: %v", err)
	}
	book1ID, _ := b1Res.LastInsertId()
	if _, err := dbConn.Exec(`INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (?, 'The Founding', '["Dan Abnett"]', 1)`, book1ID); err != nil {
		t.Fatalf("insert metadata 1: %v", err)
	}
	if _, err := dbConn.Exec(`INSERT INTO book_file (book_id, path, format, size, hash, hash_algorithm, last_modified, owner_user_id) VALUES (?, ?, 'epub', 12, 'hash-founding', 'sha256', 100, 1)`, book1ID, filePath); err != nil {
		t.Fatalf("insert book_file 1: %v", err)
	}

	b2Res, err := dbConn.Exec(`INSERT INTO book (library_id, added_at, last_scanned, owner_user_id) VALUES (?, 101, 101, 1)`, libID)
	if err != nil {
		t.Fatalf("insert book 2: %v", err)
	}
	book2ID, _ := b2Res.LastInsertId()
	if _, err := dbConn.Exec(`INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (?, 'Ghostmaker', '["Dan Abnett"]', 1)`, book2ID); err != nil {
		t.Fatalf("insert metadata 2: %v", err)
	}
	if _, err := dbConn.Exec(`INSERT INTO book_file (book_id, path, format, size, hash, hash_algorithm, last_modified, owner_user_id) VALUES (?, ?, 'epub', 12, 'hash-ghostmaker', 'sha256', 101, 1)`, book2ID, filepath.Join(tempDir, "Ghostmaker.epub")); err != nil {
		t.Fatalf("insert book_file 2: %v", err)
	}

	return libID, book1ID, book2ID, filePath
}

func withSingleUser(req *http.Request) *http.Request {
	user := &AppUser{ID: 1, Username: "admin", IsAdmin: true}
	return req.WithContext(context.WithValue(req.Context(), userContextKey, user))
}

func withChiParam(req *http.Request, key, value string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, value)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func TestDeleteBookSuppressAndAllowLifecycle(t *testing.T) {
	libID, book1ID, book2ID, filePath := setupSuppressedBooksTestDB(t)

	// 1. Delete book1 with suppress=true; verify disk file is untouched and suppressed record created.
	req := withChiParam(withSingleUser(httptest.NewRequest(http.MethodDelete, "/api/books/"+strconv.FormatInt(book1ID, 10)+"?suppress=true", nil)), "bookID", strconv.FormatInt(book1ID, 10))
	rec := httptest.NewRecorder()
	deleteBookHandler(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("deleteBookHandler status = %d, want 204 (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filePath); err != nil {
		t.Fatalf("expected file on disk to remain untouched: %v", err)
	}

	// 2. Delete book2 via bulk-delete with suppress=true.
	bulkBody, _ := json.Marshal(map[string]any{"book_ids": []int64{book2ID}, "suppress": true})
	bulkReq := withSingleUser(httptest.NewRequest(http.MethodPost, "/api/books/bulk-delete", bytes.NewReader(bulkBody)))
	bulkRec := httptest.NewRecorder()
	bulkDeleteBooksHandler(bulkRec, bulkReq)
	if bulkRec.Code != http.StatusOK {
		t.Fatalf("bulkDeleteBooksHandler status = %d, want 200 (%s)", bulkRec.Code, bulkRec.Body.String())
	}

	// 3. List suppressed books.
	listReq := withSingleUser(httptest.NewRequest(http.MethodGet, "/api/suppressed-books?library_id="+strconv.FormatInt(libID, 10), nil))
	listRec := httptest.NewRecorder()
	listSuppressedBooksHandler(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("listSuppressedBooksHandler status = %d, want 200", listRec.Code)
	}
	var items []SuppressedBookFile
	if err := json.Unmarshal(listRec.Body.Bytes(), &items); err != nil {
		t.Fatalf("unmarshal suppressed list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(suppressed) = %d, want 2", len(items))
	}

	// 4. Allow one entry individually.
	allowReq := withChiParam(withSingleUser(httptest.NewRequest(http.MethodDelete, "/api/suppressed-books/"+strconv.FormatInt(items[0].ID, 10), nil)), "id", strconv.FormatInt(items[0].ID, 10))
	allowRec := httptest.NewRecorder()
	allowSuppressedBookHandler(allowRec, allowReq)
	if allowRec.Code != http.StatusNoContent {
		t.Fatalf("allowSuppressedBookHandler status = %d, want 204", allowRec.Code)
	}

	// 5. Bulk allow remaining entry.
	bulkAllowBody, _ := json.Marshal(map[string]any{"ids": []int64{items[1].ID}})
	bulkAllowReq := withSingleUser(httptest.NewRequest(http.MethodPost, "/api/suppressed-books/allow", bytes.NewReader(bulkAllowBody)))
	bulkAllowRec := httptest.NewRecorder()
	bulkAllowSuppressedBooksHandler(bulkAllowRec, bulkAllowReq)
	if bulkAllowRec.Code != http.StatusOK {
		t.Fatalf("bulkAllowSuppressedBooksHandler status = %d, want 200", bulkAllowRec.Code)
	}

	// 6. Verify list is now empty.
	listRec2 := httptest.NewRecorder()
	listSuppressedBooksHandler(listRec2, withSingleUser(httptest.NewRequest(http.MethodGet, "/api/suppressed-books", nil)))
	var remaining []SuppressedBookFile
	_ = json.Unmarshal(listRec2.Body.Bytes(), &remaining)
	if len(remaining) != 0 {
		t.Fatalf("expected 0 suppressed books remaining, got %d", len(remaining))
	}
}
