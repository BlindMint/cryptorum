package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"cryptorum/internal/auth"
	"cryptorum/internal/config"
	"cryptorum/internal/db"
	"cryptorum/internal/scanner"
)

func TestFilterQueryTokensNeverDropsNonEmptyQuery(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "blank", query: "   ", want: nil},
		{name: "stop word only", query: "the", want: []string{"the"}},
		{name: "multiple stop words", query: "the of and", want: []string{"the", "of", "and"}},
		{name: "single char letter", query: "a", want: []string{"a"}},
		{name: "single char digit", query: "1", want: []string{"1"}},
		{name: "punctuation only", query: "!!!", want: []string{"!!!"}},
		{name: "normal words keep stop-word pruning", query: "the dune", want: []string{"dune"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := filterQueryTokens(tc.query)
			if len(got) != len(tc.want) {
				t.Fatalf("filterQueryTokens(%q) = %#v, want %#v", tc.query, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("filterQueryTokens(%q)[%d] = %q, want %q", tc.query, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBuildBulkFilterQueryDoesNotMatchAllOnStopWordQuery(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer testDB.Close()

	prevDB := appDB
	appDB = testDB
	t.Cleanup(func() { appDB = prevDB })

	if _, err := testDB.Exec(`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Books', 1)`); err != nil {
		t.Fatalf("insert library: %v", err)
	}
	for _, b := range []struct {
		id    int64
		title string
		path  string
	}{
		{1, "The Hobbit", "/books/hobbit.epub"},
		{2, "Dune", "/books/dune.epub"},
	} {
		if _, err := testDB.Exec(`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (?, 1, 100, 100, 1)`, b.id); err != nil {
			t.Fatalf("insert book: %v", err)
		}
		if _, err := testDB.Exec(`INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (?, ?, ?, 'epub', 100, ?, 100, 1)`, b.id, b.id, b.path, b.title); err != nil {
			t.Fatalf("insert file: %v", err)
		}
		if _, err := testDB.Exec(`INSERT INTO book_metadata (book_id, title, authors) VALUES (?, ?, '["Author"]')`, b.id, b.title); err != nil {
			t.Fatalf("insert metadata: %v", err)
		}
	}

	query, args := buildBulkFilterQuery(&AppUser{ID: 1, IsAdmin: true}, bulkFilterRequest{Query: "the"})
	rows, err := testDB.Query(query, args...)
	if err != nil {
		t.Fatalf("query bulk filter: %v", err)
	}
	defer rows.Close()

	var matched []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		matched = append(matched, id)
	}
	if len(matched) != 1 || matched[0] != 1 {
		t.Fatalf("matched book IDs for query 'the' = %v, want [1]", matched)
	}
}

func TestDeleteLibraryHandlerCleansForeignKeyDependentsAndFTS(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer testDB.Close()

	prevDB := appDB
	appDB = testDB
	t.Cleanup(func() { appDB = prevDB })

	for _, stmt := range []string{
		`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Comics', 1)`,
		`INSERT INTO library_path (library_id, path) VALUES (1, '/books/comics')`,
		`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (10, 1, 100, 100, 1)`,
		`INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (10, 10, '/books/comics/issue1.cbz', 'cbz', 100, 'h10', 100, 1)`,
		`INSERT INTO book_metadata (book_id, title, authors) VALUES (10, 'Unique Galactic Saga', '["Author"]')`,
		`INSERT INTO bookmark (book_id, file_id, cfi, label, created_at) VALUES (10, 10, 'p1', 'Mark', 100)`,
		`INSERT INTO annotation (book_id, file_id, selected_text, created_at) VALUES (10, 10, 'Highlight', 100)`,
		`INSERT INTO notebook (id, name, created_at) VALUES (1, 'Notes', 100)`,
		`INSERT INTO notebook_entry (notebook_id, book_id, content, created_at) VALUES (1, 10, 'Body', 100)`,
	} {
		if _, err := testDB.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/libraries/1", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("libraryID", "1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	rec := httptest.NewRecorder()

	deleteLibraryHandler(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("deleteLibraryHandler status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}

	var ftsCount int
	if err := testDB.QueryRow(`SELECT COUNT(*) FROM book_fts WHERE book_fts MATCH 'Galactic'`).Scan(&ftsCount); err != nil {
		t.Fatalf("query book_fts: %v", err)
	}
	if ftsCount != 0 {
		t.Fatalf("book_fts still contains %d rows after library deletion", ftsCount)
	}
}

func TestRebuildFTSAndTriggersKeepIndexSynchronized(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer testDB.Close()

	if _, err := testDB.Exec(`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Books', 1)`); err != nil {
		t.Fatalf("insert library: %v", err)
	}
	if _, err := testDB.Exec(`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (1, 1, 100, 100, 1)`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := testDB.Exec(`INSERT INTO book_metadata (book_id, title, authors, description, series) VALUES (1, 'Original Nebula', '["Frank Herbert"]', NULL, NULL)`); err != nil {
		t.Fatalf("insert metadata: %v", err)
	}

	countMatches := func(term string) int {
		var n int
		if err := testDB.QueryRow(`SELECT COUNT(*) FROM book_fts WHERE book_fts MATCH ?`, term).Scan(&n); err != nil {
			t.Fatalf("match %q: %v", term, err)
		}
		return n
	}

	if got := countMatches("Nebula"); got != 1 {
		t.Fatalf("after insert: match Nebula = %d, want 1", got)
	}

	if _, err := testDB.Exec(`UPDATE book_metadata SET title = 'Revised Arrakis' WHERE book_id = 1`); err != nil {
		t.Fatalf("update metadata: %v", err)
	}
	if got := countMatches("Nebula"); got != 0 {
		t.Fatalf("after update: stale Nebula match = %d, want 0", got)
	}
	if got := countMatches("Arrakis"); got != 1 {
		t.Fatalf("after update: match Arrakis = %d, want 1", got)
	}

	sc := scanner.New(testDB.DB, tempDir, filepath.Join(tempDir, "covers"))
	if err := sc.RebuildFTS(); err != nil {
		t.Fatalf("RebuildFTS: %v", err)
	}
	if got := countMatches("Arrakis"); got != 1 {
		t.Fatalf("after RebuildFTS: match Arrakis = %d, want 1", got)
	}
	if got := countMatches("Herbert"); got != 1 {
		t.Fatalf("after RebuildFTS: match Herbert = %d, want 1", got)
	}

	if _, err := testDB.Exec(`DELETE FROM book_metadata WHERE book_id = 1`); err != nil {
		t.Fatalf("delete metadata: %v", err)
	}
	if got := countMatches("Arrakis"); got != 0 {
		t.Fatalf("after delete: match Arrakis = %d, want 0", got)
	}
}

func TestRestoreBackupValidatesCorruptFileAndRebindsSessionStore(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}

	prevDB := appDB
	prevConfig := appConfig
	prevScanner := appScanner
	prevSessionStore := sessionStore
	prevWatcher := appWatcher
	t.Cleanup(func() {
		if appDB != nil && appDB != prevDB {
			_ = appDB.Close()
		}
		appDB = prevDB
		appConfig = prevConfig
		appScanner = prevScanner
		sessionStore = prevSessionStore
		appWatcher = prevWatcher
	})

	appDB = testDB
	appWatcher = nil
	appConfig = &config.Config{
		Server: config.ServerConfig{DataPath: tempDir},
		Auth:   config.AuthConfig{SessionDuration: time.Hour},
		Scan:   config.ScanConfig{PreparationWorkers: 2},
	}
	appScanner = scanner.NewWithWorkers(appDB.DB, tempDir, appConfig.GetCoversPath(), 2)
	sessionStore = auth.NewStore(appDB.DB, time.Hour)

	if _, err := ensureBootstrapUser(); err != nil {
		t.Fatalf("ensureBootstrapUser: %v", err)
	}

	// Create a valid backup first.
	backupDir := appConfig.GetBackupsPath()
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatalf("mkdir backups: %v", err)
	}
	validBackup := filepath.Join(backupDir, "valid-backup.db")
	if err := appDB.Backup(validBackup); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Write a corrupt backup and ensure RestoreBackupHandler rejects it without harming live DB.
	corruptBackup := filepath.Join(backupDir, "corrupt-backup.db")
	if err := os.WriteFile(corruptBackup, []byte("not a sqlite database"), 0o644); err != nil {
		t.Fatalf("write corrupt backup: %v", err)
	}

	invokeRestore := func(name string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/backups/"+name+"/restore", nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("backupName", name)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
		rec := httptest.NewRecorder()
		RestoreBackupHandler(rec, req)
		return rec
	}

	rec := invokeRestore("corrupt-backup.db")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("corrupt restore status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if err := appDB.Ping(); err != nil {
		t.Fatalf("live DB unavailable after rejected corrupt backup: %v", err)
	}

	// Now restore the valid backup and verify sessionStore works on the reopened DB.
	rec = invokeRestore("valid-backup.db")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid restore status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	sess, err := sessionStore.CreateSession(1, "admin")
	if err != nil {
		t.Fatalf("sessionStore.CreateSession failed after backup restore (stale closed DB handle): %v", err)
	}
	if _, err := sessionStore.ValidateSession(sess.ID); err != nil {
		t.Fatalf("sessionStore.ValidateSession failed after backup restore: %v", err)
	}
}

func TestValidateExternalCoverURLAndPublicIP(t *testing.T) {
	urlTests := []struct {
		name    string
		rawURL  string
		wantErr bool
	}{
		{name: "valid https", rawURL: "https://covers.openlibrary.org/b/id/123-L.jpg", wantErr: false},
		{name: "valid http", rawURL: "http://books.google.com/cover.jpg", wantErr: false},
		{name: "file scheme", rawURL: "file:///etc/passwd", wantErr: true},
		{name: "ftp scheme", rawURL: "ftp://example.com/cover.jpg", wantErr: true},
		{name: "localhost", rawURL: "http://localhost:6060/api/health", wantErr: true},
		{name: "sub-localhost", rawURL: "http://app.localhost/cover.jpg", wantErr: true},
		{name: "loopback v4", rawURL: "http://127.0.0.1:6060/cover.jpg", wantErr: true},
		{name: "loopback v6", rawURL: "http://[::1]:6060/cover.jpg", wantErr: true},
		{name: "metadata link-local", rawURL: "http://169.254.169.254/latest/meta-data/", wantErr: true},
		{name: "rfc1918 private", rawURL: "http://10.0.0.5/internal", wantErr: true},
		{name: "cgnat", rawURL: "http://100.64.0.1/internal", wantErr: true},
		{name: "v4-mapped v6 loopback", rawURL: "http://[::ffff:127.0.0.1]/secret", wantErr: true},
	}

	for _, tc := range urlTests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateExternalCoverURL(tc.rawURL)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateExternalCoverURL(%q) err = %v, wantErr %v", tc.rawURL, err, tc.wantErr)
			}
		})
	}

	if !isPublicExternalIP(net.ParseIP("93.184.216.34")) {
		t.Fatalf("expected public IPv4 to be allowed")
	}
	if isPublicExternalIP(net.ParseIP("192.168.1.1")) {
		t.Fatalf("expected private IPv4 to be blocked")
	}
}

func TestResolveContainedPathRejectsTraversal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "exploded")
	opfDir := filepath.Join(root, "OEBPS")

	tests := []struct {
		name    string
		base    string
		rel     string
		wantErr bool
	}{
		{name: "valid opf", base: root, rel: "OEBPS/content.opf", wantErr: false},
		{name: "valid chapter", base: opfDir, rel: "Text/ch01.xhtml", wantErr: false},
		{name: "escape from root", base: root, rel: "../secret.txt", wantErr: true},
		{name: "escape from opfDir", base: opfDir, rel: "../../etc/passwd", wantErr: true},
		{name: "empty path", base: root, rel: "   ", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveContainedPath(root, tc.base, tc.rel)
			if (err != nil) != tc.wantErr {
				t.Fatalf("resolveContainedPath(%q, %q) = (%q, %v), wantErr %v", tc.base, tc.rel, got, err, tc.wantErr)
			}
		})
	}
}

func TestGetBookTextHandlerRejectsUnsupportedBinaryFormat(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer testDB.Close()

	prevDB := appDB
	appDB = testDB
	t.Cleanup(func() { appDB = prevDB })

	cbzPath := filepath.Join(tempDir, "comic.cbz")
	if err := os.WriteFile(cbzPath, bytes.Repeat([]byte("PK"), 64), 0o644); err != nil {
		t.Fatalf("write cbz: %v", err)
	}

	if _, err := testDB.Exec(`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Comics', 1)`); err != nil {
		t.Fatalf("insert library: %v", err)
	}
	if _, err := testDB.Exec(`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (5, 1, 100, 100, 1)`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := testDB.Exec(`INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (5, 5, ?, 'cbz', 128, 'h5', 100, 1)`, cbzPath); err != nil {
		t.Fatalf("insert file: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/books/5/text", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("bookID", "5")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	rec := httptest.NewRecorder()

	GetBookTextHandler(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnsupportedMediaType, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "text-extractable") {
		t.Fatalf("unexpected response body: %s", rec.Body.String())
	}
}
