package folderbrowse

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestRootAndPathConfinement(t *testing.T) {
	base := t.TempDir()
	rootPath := filepath.Join(base, "books")
	outside := filepath.Join(base, "private")
	for _, dir := range []string{rootPath, outside} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(rootPath, "escape")); err != nil {
		t.Fatal(err)
	}
	root, err := NewRoot("Books", rootPath, []string{outside})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"../private", "/etc", "a/../../private", "a\\..\\private", "escape/secret.txt"} {
		if _, err := Resolve(root, value); err == nil {
			t.Fatalf("escaped via %q", value)
		}
	}
	if _, err := NewRoot("Private", outside, []string{outside}); err == nil {
		t.Fatal("approved private data root")
	}
	if _, err := NewRoot("Everything", base, []string{outside}); err == nil {
		t.Fatal("approved parent of private storage")
	}
	if _, err := NewRoot("Alias", filepath.Join(rootPath, "escape"), []string{outside}); err == nil {
		t.Fatal("approved symlink to private storage")
	}
	if Within(rootPath, rootPath+"-private/secret.txt") {
		t.Fatal("prefix collision accepted")
	}
}

func TestLiveListingIncludesEmptyAndUnindexedAndDoesNotFollowCycles(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "empty"), 0755)
	_ = os.Mkdir(filepath.Join(dir, "nested"), 0755)
	_ = os.WriteFile(filepath.Join(dir, "nested", "Book 2.epub"), []byte("book"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "cover.png"), []byte("image"), 0600)
	_ = os.Symlink(".", filepath.Join(dir, "loop"))
	root, err := NewRoot("Books", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries, truncated, unreadable, err := List(context.Background(), root, "", true, false)
	if err != nil || truncated || unreadable != 0 {
		t.Fatalf("listing: %v %v %d", err, truncated, unreadable)
	}
	found := map[string]string{}
	for _, entry := range entries {
		found[entry.Path] = entry.Kind
	}
	if found["empty"] != "directory" || found["nested/Book 2.epub"] != "file" || found["cover.png"] != "file" || found["loop"] != "directory" {
		t.Fatalf("missing real entries: %v", found)
	}
	if len(entries) != 5 {
		t.Fatalf("followed cycle: %d", len(entries))
	}
	dirs, _, _, err := List(context.Background(), root, "", false, true)
	if err != nil || len(dirs) != 3 {
		t.Fatalf("folder tree: %v %v", dirs, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := List(ctx, root, "", true, false); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestNaturalOrderAndFuzzyPaths(t *testing.T) {
	names := []string{"Book 10", "Book 2", "Book 01a", "Book 1b", "Book 1"}
	sort.Slice(names, func(i, j int) bool { return NaturalLess(names[i], names[j]) })
	want := []string{"Book 1", "Book 01a", "Book 1b", "Book 2", "Book 10"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order=%v", names)
		}
	}
	for _, query := range []string{"dune", "dn", "herbert dune", "HERBERT", "cafe"} {
		if Score(query, "Herbert/Café/Dune.epub") == 0 {
			t.Fatalf("did not match %q", query)
		}
	}
	if Score("unrelated", "Herbert/Dune.epub") != 0 {
		t.Fatal("unrelated match")
	}
}
