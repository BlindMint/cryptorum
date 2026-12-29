package scanner

import (
	"os"
	"path/filepath"
	"testing"

	appdb "cryptorum/internal/db"
)

func TestScannerSkipsSuppressedFilesByPathAndHash(t *testing.T) {
	tempDir := t.TempDir()
	dbConn, err := appdb.New(tempDir)
	if err != nil {
		t.Fatalf("appdb.New: %v", err)
	}
	defer dbConn.Close()

	libDir := filepath.Join(tempDir, "books")
	if err := os.MkdirAll(libDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	bookPath := filepath.Join(libDir, "Sample Book.txt")
	content := []byte("Chapter 1\n\nThis is a sample book used for suppression testing.\n")
	if err := os.WriteFile(bookPath, content, 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	res, err := dbConn.Exec(`INSERT INTO library (name, owner_user_id) VALUES ('Test Library', 1)`)
	if err != nil {
		t.Fatalf("insert library: %v", err)
	}
	libID, _ := res.LastInsertId()
	if _, err := dbConn.Exec(`INSERT INTO library_path (library_id, path) VALUES (?, ?)`, libID, libDir); err != nil {
		t.Fatalf("insert library_path: %v", err)
	}

	s := New(dbConn.DB, tempDir, filepath.Join(tempDir, "covers"))

	// Initial scan imports the book.
	imported, err := s.ScanLibrary(libID, []string{libDir})
	if err != nil {
		t.Fatalf("initial ScanLibrary: %v", err)
	}
	if imported != 1 {
		t.Fatalf("initial imported = %d, want 1", imported)
	}

	var fileHash string
	if err := dbConn.QueryRow(`SELECT hash FROM book_file WHERE path = ?`, bookPath).Scan(&fileHash); err != nil {
		t.Fatalf("query file hash: %v", err)
	}

	// Simulate deleting book with suppress=true (file remains on disk).
	if _, err := dbConn.Exec(`
		INSERT INTO suppressed_book_file (
			library_id, path, file_name, file_hash, hash_algorithm, file_size,
			book_title, book_authors, format, reason, created_at, owner_user_id
		) VALUES (?, ?, ?, ?, 'sha256', ?, 'Sample Book', '[]', 'txt', 'deleted', 1000, 1)
	`, libID, bookPath, filepath.Base(bookPath), fileHash, len(content)); err != nil {
		t.Fatalf("insert suppressed_book_file: %v", err)
	}
	for _, stmt := range []string{
		`DELETE FROM book_metadata`,
		`DELETE FROM book_file`,
		`DELETE FROM book`,
	} {
		if _, err := dbConn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	// Rescan at the same path: skipped.
	imported, err = s.ScanLibrary(libID, []string{libDir})
	if err != nil {
		t.Fatalf("suppressed rescan: %v", err)
	}
	if imported != 0 {
		t.Fatalf("suppressed rescan imported = %d, want 0", imported)
	}

	// Rename the file on disk (same hash, different path): still skipped by hash!
	renamedPath := filepath.Join(libDir, "Sample Book Renamed.txt")
	if err := os.Rename(bookPath, renamedPath); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	imported, err = s.ScanLibrary(libID, []string{libDir})
	if err != nil {
		t.Fatalf("renamed rescan: %v", err)
	}
	if imported != 0 {
		t.Fatalf("renamed suppressed rescan imported = %d, want 0", imported)
	}

	// Allow the file again: next scan re-imports it cleanly.
	if _, err := dbConn.Exec(`DELETE FROM suppressed_book_file WHERE library_id = ?`, libID); err != nil {
		t.Fatalf("clear suppression: %v", err)
	}
	imported, err = s.ScanLibrary(libID, []string{libDir})
	if err != nil {
		t.Fatalf("re-allowed rescan: %v", err)
	}
	if imported != 1 {
		t.Fatalf("re-allowed rescan imported = %d, want 1", imported)
	}
}
