package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cryptorum/internal/db"
)

func TestDetectContentTypeAndServeFileWithRangePreservesHeaders(t *testing.T) {
	tests := []struct {
		file string
		want string
	}{
		{file: "book.mp3", want: "audio/mpeg"},
		{file: "book.m4b", want: "audio/mp4"},
		{file: "book.m4a", want: "audio/mp4"},
		{file: "book.flac", want: "audio/flac"},
		{file: "book.ogg", want: "audio/ogg"},
		{file: "book.opus", want: "audio/opus"},
		{file: "book.wav", want: "audio/wav"},
		{file: "comic.cb7", want: "application/x-7z-compressed"},
		{file: "comic.cbt", want: "application/x-tar"},
		{file: "ebook.azw3", want: "application/x-mobipocket-ebook"},
	}

	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			if got := detectContentType(tc.file); got != tc.want {
				t.Fatalf("detectContentType(%q) = %q, want %q", tc.file, got, tc.want)
			}
		})
	}

	audioPath := filepath.Join(t.TempDir(), "sample.m4b")
	if err := os.WriteFile(audioPath, []byte("fake-audio-data"), 0o644); err != nil {
		t.Fatalf("write audio file: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/books/1/file", nil)
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "audio/mp4")
	rec.Header().Set("Cache-Control", "private, max-age=86400")
	serveFileWithRange(rec, req, audioPath)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/mp4" {
		t.Fatalf("Content-Type = %q, want audio/mp4", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=86400" {
		t.Fatalf("Cache-Control = %q, want private, max-age=86400", got)
	}
}

func TestCbrArchiveCommandsOrderAndBsdtarSeparator(t *testing.T) {
	cb7Cmds := cbrArchiveCommandsForFile("/books/vol1.cb7")
	if len(cb7Cmds) == 0 || cb7Cmds[0].name != "7z" {
		t.Fatalf("cb7 first extractor = %+v, want 7z", cb7Cmds)
	}
	cbtCmds := cbrArchiveCommandsForFile("/books/vol1.cbt")
	if len(cbtCmds) == 0 || cbtCmds[0].name != "bsdtar" {
		t.Fatalf("cbt first extractor = %+v, want bsdtar", cbtCmds)
	}
	args := cbtCmds[0].args("/books/vol1.cbt", "--option-like-entry.jpg")
	if len(args) < 4 || args[2] != "--" || args[3] != "--option-like-entry.jpg" {
		t.Fatalf("bsdtar args missing -- separator: %#v", args)
	}
}

func TestPlainTextFallbackCacheValidatesWithoutEPUB(t *testing.T) {
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "book.mobi")
	if err := os.WriteFile(sourcePath, []byte("source"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	paths := textBookCachePaths{
		BaseDir:        filepath.Join(dir, "cache"),
		NormalizedEPUB: filepath.Join(dir, "cache", "canonical", "book.epub"),
		HTMLCachePath:  filepath.Join(dir, "cache", "continuous.html"),
		TextCachePath:  filepath.Join(dir, "cache", "plain.txt"),
		TocCachePath:   filepath.Join(dir, "cache", "toc.json"),
		MetaCachePath:  filepath.Join(dir, "cache", "meta.json"),
		CSSCachePath:   filepath.Join(dir, "cache", "styles.css"),
		VersionPath:    filepath.Join(dir, "cache", "version.txt"),
	}

	result := &ConversionResult{
		HTMLContent: "<p>Hello world</p>",
		PlainText:   "Hello world",
		TOC:         []TocItem{},
	}
	if _, err := writeProcessedTextBookCache(result, paths); err != nil {
		t.Fatalf("writeProcessedTextBookCache: %v", err)
	}
	if !isProcessedTextBookCacheValid(paths, sourcePath) {
		t.Fatalf("expected plain-text fallback cache to be valid without NormalizedEPUB")
	}
	loaded, err := loadProcessedTextBook(paths)
	if err != nil {
		t.Fatalf("loadProcessedTextBook: %v", err)
	}
	if loaded.EPUBPath != "" {
		t.Fatalf("expected empty EPUBPath when normalized EPUB does not exist, got %q", loaded.EPUBPath)
	}
}

func TestRecoverInterruptedBackgroundJobs(t *testing.T) {
	tempDir := t.TempDir()
	testDB, err := db.New(tempDir)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer testDB.Close()

	prevDB := appDB
	appDB = testDB
	t.Cleanup(func() { appDB = prevDB })

	for _, row := range []struct {
		jobType string
		status  string
	}{
		{"metadata_lookup", "running"},
		{"metadata_apply", "queued"},
		{"bulk_metadata_update", "cancelling"},
		{"cover_regenerate", "running"},
		{"database_backup", "running"},
		{"library_scan", "paused"}, // should NOT be touched by recoverInterruptedBackgroundJobs
	} {
		if _, err := testDB.Exec(`
			INSERT INTO metadata_job (job_type, title, status, total_items, completed_items, failed_items, created_at)
			VALUES (?, 'Job', ?, 1, 0, 0, 100)
		`, row.jobType, row.status); err != nil {
			t.Fatalf("insert job %v: %v", row, err)
		}
	}

	recoverInterruptedBackgroundJobs()

	checkStatus := func(jobType, want string) {
		t.Helper()
		var got string
		if err := testDB.QueryRow(`SELECT status FROM metadata_job WHERE job_type = ?`, jobType).Scan(&got); err != nil {
			t.Fatalf("query %s: %v", jobType, err)
		}
		if got != want {
			t.Fatalf("%s status = %q, want %q", jobType, got, want)
		}
	}

	checkStatus("metadata_lookup", "failed")
	checkStatus("metadata_apply", "failed")
	checkStatus("bulk_metadata_update", "cancelled")
	checkStatus("cover_regenerate", "failed")
	checkStatus("database_backup", "failed")
	checkStatus("library_scan", "paused")
}

func TestTrustedProxyRealIPMiddlewareAndLongRunningRoutes(t *testing.T) {
	t.Run("ignores X-Forwarded-For from untrusted public peer", func(t *testing.T) {
		var observed string
		h := trustedProxyRealIPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			observed = r.RemoteAddr
		}))
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "198.51.100.25:43210"
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if observed != "198.51.100.25:43210" {
			t.Fatalf("RemoteAddr = %q, want original untrusted peer", observed)
		}
	})

	t.Run("honors X-Forwarded-For from private reverse proxy", func(t *testing.T) {
		var observed string
		h := trustedProxyRealIPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			observed = r.RemoteAddr
		}))
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "172.18.0.2:43210"
		req.Header.Set("X-Forwarded-For", "203.0.113.9, 172.18.0.2")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if observed != "203.0.113.9" {
			t.Fatalf("RemoteAddr = %q, want 203.0.113.9", observed)
		}
	})

	for _, path := range []string{"/api/events", "/api/books/1/file", "/api/books/1/files/2/convert", "/api/backups/a.db/download", "/api/audio/items/1/stream"} {
		if !isLongRunningRoute(path) {
			t.Fatalf("expected %q to bypass 60s request timeout", path)
		}
	}
	if isLongRunningRoute("/api/books") {
		t.Fatalf("expected /api/books to remain subject to request timeout")
	}
}

func TestUniqueBackupFilePathAndForbiddenSystemDirs(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 10, 20, 30, 0, time.UTC)
	first := uniqueBackupFilePath(dir, now)
	if !strings.HasSuffix(first, "cryptorum-20261215-102030.db") {
		t.Fatalf("first path = %q", first)
	}
	if err := os.WriteFile(first, []byte("x"), 0o644); err != nil {
		t.Fatalf("write first: %v", err)
	}
	second := uniqueBackupFilePath(dir, now)
	if !strings.HasSuffix(second, "cryptorum-20261215-102030-2.db") {
		t.Fatalf("second path = %q, want -2 suffix", second)
	}

	if !isForbiddenSystemDir("/") || !isForbiddenSystemDir("/etc/passwd") {
		t.Fatalf("expected system paths to be forbidden")
	}
	if isForbiddenSystemDir(dir) {
		t.Fatalf("expected temp dir %q to be allowed", dir)
	}
}

func TestMediaScopeMatchesPath(t *testing.T) {
	if !mediaScopeMatchesPath("audio", "/media/book.m4b") {
		t.Fatalf("expected audio scope to allow m4b")
	}
	if mediaScopeMatchesPath("audio", "/media/book.epub") {
		t.Fatalf("expected audio scope to reject epub")
	}
	if !mediaScopeMatchesPath("books", "/media/book.epub") {
		t.Fatalf("expected books scope to allow epub")
	}
	if mediaScopeMatchesPath("books", "/media/track.mp3") {
		t.Fatalf("expected books scope to reject mp3")
	}
	if !mediaScopeMatchesPath("mixed", "/media/track.mp3") {
		t.Fatalf("expected mixed scope to allow mp3")
	}
}
