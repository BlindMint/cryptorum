package watcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStartDoesNotCreateMissingLibraryDirectories(t *testing.T) {
	tempDir := t.TempDir()
	missingLib := filepath.Join(tempDir, "unmounted-nas", "books")
	bookdrop := filepath.Join(tempDir, "bookdrop")

	w, err := New(nil, tempDir, bookdrop, nil)
	if err != nil {
		t.Fatalf("watcher.New: %v", err)
	}
	defer w.Stop()

	if err := w.Start([]string{missingLib}); err != nil {
		t.Fatalf("watcher.Start: %v", err)
	}

	if _, err := os.Stat(missingLib); !os.IsNotExist(err) {
		t.Fatalf("expected missing library path %q not to be created, stat err = %v", missingLib, err)
	}
	if info, err := os.Stat(bookdrop); err != nil || !info.IsDir() {
		t.Fatalf("expected bookdrop directory %q to exist, err = %v", bookdrop, err)
	}
}

func TestIsPathWithinDirEnforcesPathBoundary(t *testing.T) {
	tests := []struct {
		name string
		path string
		dir  string
		want bool
	}{
		{name: "file inside bookdrop", path: "/books/drop/novel.epub", dir: "/books/drop", want: true},
		{name: "nested inside bookdrop", path: "/books/drop/sub/novel.epub", dir: "/books/drop", want: true},
		{name: "sibling prefix collision", path: "/books/dropbox/novel.epub", dir: "/books/drop", want: false},
		{name: "empty dir", path: "/books/drop/novel.epub", dir: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPathWithinDir(tc.path, tc.dir); got != tc.want {
				t.Fatalf("isPathWithinDir(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
			}
		})
	}
}
