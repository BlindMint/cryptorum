package watcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStartDoesNotCreateMissingLibraryDirectories(t *testing.T) {
	tempDir := t.TempDir()
	missingLib := filepath.Join(tempDir, "unmounted-nas", "books")

	w, err := New(nil, tempDir, nil)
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
}
