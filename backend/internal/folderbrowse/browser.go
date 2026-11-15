// Package folderbrowse provides read-only navigation confined to approved roots.
package folderbrowse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const WalkLimit = 50000

var ErrPath = errors.New("path is outside the approved content root")

type Root struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Available bool   `json:"available"`
	Physical  string `json:"-"`
}

type Entry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	Size        int64  `json:"size"`
	ModifiedAt  int64  `json:"modified_at"`
	Format      string `json:"format"`
	Link        bool   `json:"link,omitempty"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Absolute    string `json:"-"`
	Physical    string `json:"-"`
}

func Within(base, candidate string) bool {
	relative, err := filepath.Rel(filepath.Clean(base), filepath.Clean(candidate))
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func Relative(value string) (string, error) {
	if value == "" || value == "." {
		return ".", nil
	}
	if !fs.ValidPath(value) || strings.Contains(value, "\\") || strings.ContainsRune(value, 0) || filepath.IsAbs(value) {
		return "", ErrPath
	}
	return value, nil
}

func NewRoot(name, directory string, forbidden []string) (Root, error) {
	directory = filepath.Clean(directory)
	if !filepath.IsAbs(directory) || directory == string(filepath.Separator) {
		return Root{}, ErrPath
	}
	physical, err := filepath.EvalSymlinks(directory)
	available := err == nil
	if !available {
		physical = directory
	}
	for _, deny := range forbidden {
		deny = filepath.Clean(deny)
		if Within(deny, directory) || Within(directory, deny) || Within(deny, physical) || Within(physical, deny) {
			return Root{}, ErrPath
		}
	}
	if available {
		info, err := os.Stat(physical)
		available = err == nil && info.IsDir()
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(directory)
	}
	sum := sha256.Sum256([]byte(directory))
	return Root{ID: hex.EncodeToString(sum[:8]), Name: name, Path: directory, Physical: physical, Available: available}, nil
}

func Resolve(root Root, relative string) (string, error) {
	relative, err := Relative(relative)
	if err != nil {
		return "", err
	}
	safe, err := os.OpenRoot(root.Physical)
	if err != nil {
		return "", err
	}
	defer safe.Close()
	file, err := safe.Open(filepath.FromSlash(relative))
	if err != nil {
		return "", err
	}
	defer file.Close()
	physical, err := filepath.EvalSymlinks(filepath.Join(root.Physical, filepath.FromSlash(relative)))
	if err != nil {
		return "", err
	}
	if !Within(root.Physical, physical) {
		return "", ErrPath
	}
	return physical, nil
}

func List(ctx context.Context, root Root, relative string, recursive, directoriesOnly bool) ([]Entry, bool, int, error) {
	relative, err := Relative(relative)
	if err != nil {
		return nil, false, 0, err
	}
	safe, err := os.OpenRoot(root.Physical)
	if err != nil {
		return nil, false, 0, err
	}
	defer safe.Close()
	dir, err := safe.Open(filepath.FromSlash(relative))
	if err != nil {
		return nil, false, 0, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		dir.Close()
		return nil, false, 0, ErrPath
	}
	entries := []Entry{}
	truncated := false
	unreadable := 0
	visited := 0
	add := func(rel string, entry fs.DirEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		visited++
		if visited > WalkLimit {
			truncated = true
			return fs.SkipAll
		}
		link := entry.Type()&os.ModeSymlink != 0
		itemInfo, err := safe.Stat(filepath.FromSlash(rel))
		if err != nil {
			unreadable++
			if !directoriesOnly {
				entries = append(entries, Entry{Name: entry.Name(), Path: rel, Kind: "file", Link: link, Unavailable: true})
			}
			return nil
		}
		if !itemInfo.IsDir() && !itemInfo.Mode().IsRegular() {
			return nil
		}
		if directoriesOnly && !itemInfo.IsDir() {
			return nil
		}
		physical, err := filepath.EvalSymlinks(filepath.Join(root.Physical, filepath.FromSlash(rel)))
		if err != nil || !Within(root.Physical, physical) {
			unreadable++
			return nil
		}
		kind := "file"
		if itemInfo.IsDir() {
			kind = "directory"
		}
		entries = append(entries, Entry{Name: entry.Name(), Path: rel, Kind: kind, Size: itemInfo.Size(), ModifiedAt: itemInfo.ModTime().Unix(),
			Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(entry.Name())), "."), Link: link,
			Absolute: filepath.Join(root.Path, filepath.FromSlash(rel)), Physical: physical})
		return nil
	}
	if recursive && !directoriesOnly {
		dir.Close()
		err = fs.WalkDir(safe.FS(), relative, func(rel string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if rel == relative {
					return walkErr
				}
				unreadable++
				return nil
			}
			if rel == relative {
				return nil
			}
			return add(rel, entry)
		})
	} else {
		defer dir.Close()
		items, readErr := dir.ReadDir(-1)
		if readErr != nil {
			return nil, false, 0, readErr
		}
		for _, entry := range items {
			if err = add(path.Join(relative, entry.Name()), entry); err != nil {
				if errors.Is(err, fs.SkipAll) {
					err = nil
				}
				break
			}
		}
	}
	return entries, truncated, unreadable, err
}

func Fold(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(value))
}

// Score supports ordinary terms and abbreviated, in-order filename/path searches.
func Score(query, value string) int {
	text := []rune(Fold(value))
	score := 0
	for _, term := range strings.Fields(Fold(query)) {
		if at := strings.Index(string(text), term); at >= 0 {
			score += 100
			continue
		}
		needle := []rune(term)
		index := 0
		gaps := 0
		for _, r := range text {
			if index < len(needle) && r == needle[index] {
				index++
			} else if index > 0 && index < len(needle) {
				gaps++
			}
		}
		if index != len(needle) {
			return 0
		}
		part := 40 - gaps
		if part < 1 {
			part = 1
		}
		score += part
	}
	return score
}

func NaturalLess(left, right string) bool {
	a, b := []rune(Fold(left)), []rune(Fold(right))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] >= '0' && a[i] <= '9' && b[j] >= '0' && b[j] <= '9' {
			x, y := i, j
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			av, bv := strings.TrimLeft(string(a[x:i]), "0"), strings.TrimLeft(string(b[y:j]), "0")
			if len(av) != len(bv) {
				return len(av) < len(bv)
			}
			if av != bv {
				return av < bv
			}
		} else {
			if a[i] != b[j] {
				return a[i] < b[j]
			}
			i++
			j++
		}
	}
	if i == len(a) && j != len(b) {
		return true
	}
	if j == len(b) && i != len(a) {
		return false
	}
	return left < right
}

func SortRoots(roots []Root) {
	sort.Slice(roots, func(i, j int) bool { return NaturalLess(roots[i].Name, roots[j].Name) })
}
