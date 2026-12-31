package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cryptorum/internal/db"
	"cryptorum/internal/folderbrowse"
	"cryptorum/internal/scanner"
)

type folderLibrary struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}
type folderCatalog struct {
	FileID         int64   `json:"file_id,omitempty"`
	BookID         int64   `json:"book_id,omitempty"`
	FilePath       string  `json:"-"`
	Format         string  `json:"format"`
	Size           int64   `json:"size"`
	ModifiedAt     int64   `json:"modified_at"`
	Title          string  `json:"title,omitempty"`
	CoverPath      string  `json:"cover_path,omitempty"`
	CoverUpdatedOn int64   `json:"cover_updated_on,omitempty"`
	Status         string  `json:"status,omitempty"`
	Percent        float64 `json:"percent,omitempty"`
	LibraryID      int64   `json:"library_id,omitempty"`
	LibraryName    string  `json:"library_name,omitempty"`
}
type folderEntry struct {
	folderbrowse.Entry
	Catalog   *folderCatalog `json:"catalog,omitempty"`
	RootID    string         `json:"root_id"`
	RootName  string         `json:"root_name"`
	Supported bool           `json:"supported"`
	score     int
}
type folderPage struct {
	Entries    []folderEntry `json:"entries"`
	Total      int           `json:"total"`
	Offset     int           `json:"offset"`
	Limit      int           `json:"limit"`
	HasMore    bool          `json:"has_more"`
	Truncated  bool          `json:"truncated"`
	Unreadable int           `json:"unreadable"`
}

func folderLibraries(r *http.Request) ([]folderLibrary, error) {
	clause, args := userOwnershipClause(getUserFromContext(r.Context()), "l")
	rows, err := appDB.QueryContext(r.Context(), fmt.Sprintf(db.FolderLibrariesSQL, clause), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	libraries := []folderLibrary{}
	byID := map[int64]int{}
	for rows.Next() {
		var id int64
		var name, p string
		if err := rows.Scan(&id, &name, &p); err != nil {
			return nil, err
		}
		index, ok := byID[id]
		if !ok {
			index = len(libraries)
			byID[id] = index
			libraries = append(libraries, folderLibrary{ID: id, Name: name, Paths: []string{}})
		}
		libraries[index].Paths = append(libraries[index].Paths, p)
	}
	return libraries, rows.Err()
}

func approvedFolderRoots(r *http.Request) ([]folderbrowse.Root, []folderLibrary, error) {
	libraries, err := folderLibraries(r)
	if err != nil {
		return nil, nil, err
	}
	forbidden := []string{"/data", "/app", "/proc", "/sys", "/dev", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/run", "/var"}
	if appConfig != nil && appConfig.Server.DataPath != "" {
		abs, _ := filepath.Abs(appConfig.Server.DataPath)
		forbidden = append(forbidden, abs)
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			forbidden = append(forbidden, real)
		}
	}
	roots := []folderbrowse.Root{}
	seen := map[string]bool{}
	add := func(name, p string) {
		root, err := folderbrowse.NewRoot(name, p, forbidden)
		if err != nil || seen[root.Path] {
			return
		}
		seen[root.Path] = true
		roots = append(roots, root)
	}
	if appConfig != nil && len(appConfig.Folders.Roots) > 0 {
		for _, root := range appConfig.Folders.Roots {
			add(root.Name, root.Path)
		}
	} else {
		add("Books", "/books")
		if appConfig != nil && filepath.IsAbs(appConfig.Bookdrop.Path) {
			add("Bookdrop", appConfig.Bookdrop.Path)
		}
		for _, library := range libraries {
			for _, p := range library.Paths {
				add(strings.ReplaceAll(filepath.Base(filepath.Clean(p)), "_", " "), p)
			}
		}
	}
	// The broad default /books root already exposes nested library folders. Keep
	// explicitly configured aliases, but avoid duplicate default navigation trees.
	if appConfig == nil || len(appConfig.Folders.Roots) == 0 {
		compact := []folderbrowse.Root{}
		for _, root := range roots {
			nested := false
			for _, other := range roots {
				if other.Path != root.Path && folderbrowse.Within(other.Path, root.Path) {
					nested = true
					break
				}
			}
			if !nested {
				compact = append(compact, root)
			}
		}
		roots = compact
	}
	folderbrowse.SortRoots(roots)
	return roots, libraries, nil
}

func getFolderRootsHandler(w http.ResponseWriter, r *http.Request) {
	roots, libraries, err := approvedFolderRoots(r)
	if err != nil {
		errorResponse(w, 500, "Failed to load content roots")
		return
	}
	jsonResponse(w, 200, map[string]any{"roots": roots, "libraries": libraries})
}

func folderRootForRequest(r *http.Request) (folderbrowse.Root, error) {
	roots, _, err := approvedFolderRoots(r)
	if err != nil {
		return folderbrowse.Root{}, err
	}
	for _, root := range roots {
		if root.ID == r.URL.Query().Get("root") {
			return root, nil
		}
	}
	return folderbrowse.Root{}, folderbrowse.ErrPath
}

func readFolderCatalog(r *http.Request, condition string, pathArgs []any) ([]folderCatalog, error) {
	owner := getUserFromContext(r.Context())
	clause, args := userOwnershipClause(owner, "l")
	all := append([]any{userIDForScopedRows(owner)}, args...)
	all = append(all, pathArgs...)
	rows, err := appDB.QueryContext(r.Context(), fmt.Sprintf(db.FolderCatalogSQL, clause, condition), all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []folderCatalog{}
	for rows.Next() {
		var entry folderCatalog
		if err := rows.Scan(&entry.FileID, &entry.BookID, &entry.FilePath, &entry.Format, &entry.Size, &entry.ModifiedAt, &entry.Title, &entry.CoverPath, &entry.CoverUpdatedOn, &entry.Status, &entry.Percent, &entry.LibraryID, &entry.LibraryName); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

func localFolderEntries(r *http.Request) (folderPage, error) {
	root, err := folderRootForRequest(r)
	if err != nil {
		return folderPage{}, err
	}
	onlyDirs := r.URL.Query().Get("directories") == "1"
	entries, truncated, unreadable, err := folderbrowse.List(r.Context(), root, r.URL.Query().Get("path"), r.URL.Query().Get("recursive") == "1", onlyDirs)
	if err != nil {
		return folderPage{}, err
	}
	catalog := map[string]*folderCatalog{}
	for start := 0; start < len(entries) && !onlyDirs; start += 200 {
		end := start + 200
		if end > len(entries) {
			end = len(entries)
		}
		placeholders := []string{}
		args := []any{}
		for _, entry := range entries[start:end] {
			if entry.Kind != "file" || entry.Unavailable {
				continue
			}
			placeholders = append(placeholders, "?", "?")
			args = append(args, entry.Absolute, entry.Physical)
		}
		if len(args) == 0 {
			continue
		}
		values, err := readFolderCatalog(r, "bf.path IN ("+strings.Join(placeholders, ",")+")", args)
		if err != nil {
			return folderPage{}, err
		}
		for i := range values {
			value := values[i]
			if _, ok := catalog[value.FilePath]; !ok {
				catalog[value.FilePath] = &value
			}
		}
	}
	result := folderPage{Entries: []folderEntry{}, Truncated: truncated, Unreadable: unreadable}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	idQuery := parseBookIDQuery(query)
	for _, entry := range entries {
		item := folderEntry{Entry: entry, RootID: root.ID, RootName: root.Name, Supported: scanner.IsSupportedPath(entry.Name)}
		if entry.Kind == "file" && !entry.Unavailable {
			item.Catalog = catalog[entry.Absolute]
			if item.Catalog == nil {
				item.Catalog = catalog[entry.Physical]
			}
		}
		if query != "" {
			if idQuery.OK && idQuery.Explicit {
				if item.Catalog == nil || item.Catalog.BookID != idQuery.ID {
					continue
				}
				item.score = 1000
			} else {
				item.score = folderbrowse.Score(query, entry.Name)*4 + folderbrowse.Score(query, entry.Path)*2
				if item.Catalog != nil {
					item.score += folderbrowse.Score(query, item.Catalog.Title)
					if idQuery.OK && item.Catalog.BookID == idQuery.ID {
						item.score += 1000
					}
				}
				if item.score == 0 {
					continue
				}
			}
		}
		result.Entries = append(result.Entries, item)
	}
	sortFolderEntries(result.Entries, r)
	return result, nil
}

func escapeFolderLike(value string) string {
	return strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(value)
}

func indexedFolderEntries(r *http.Request) (folderPage, error) {
	roots, _, err := approvedFolderRoots(r)
	if err != nil {
		return folderPage{}, err
	}
	result := folderPage{Entries: []folderEntry{}}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return result, nil
	}
	idQuery := parseBookIDQuery(query)
	conditions := []string{}
	args := []any{}
	for _, root := range roots {
		for _, base := range []string{root.Path, root.Physical} {
			conditions = append(conditions, `bf.path LIKE ? ESCAPE '\'`)
			args = append(args, escapeFolderLike(base+string(filepath.Separator))+"%")
		}
	}
	if len(conditions) == 0 {
		return result, nil
	}
	values, err := readFolderCatalog(r, strings.Join(conditions, " OR "), args)
	if err != nil {
		return result, err
	}
	// Prefer the most specific root when configured roots overlap.
	sort.SliceStable(roots, func(i, j int) bool { return len(roots[i].Physical) > len(roots[j].Physical) })
	seen := map[string]bool{}
	safeRoots := map[string]*os.Root{}
	defer func() {
		for _, safe := range safeRoots {
			safe.Close()
		}
	}()
	for i := range values {
		if err := r.Context().Err(); err != nil {
			return result, err
		}
		value := values[i]
		for _, root := range roots {
			base := root.Path
			if !folderbrowse.Within(base, value.FilePath) {
				base = root.Physical
			}
			if !folderbrowse.Within(base, value.FilePath) {
				continue
			}
			rel, err := filepath.Rel(base, value.FilePath)
			if err != nil {
				break
			}
			rel = filepath.ToSlash(rel)
			var score int
			if idQuery.OK && idQuery.Explicit {
				if value.BookID != idQuery.ID {
					break
				}
				score = 1000
			} else {
				score = folderbrowse.Score(query, filepath.Base(rel))*4 + folderbrowse.Score(query, root.Name+"/"+rel)*2 + folderbrowse.Score(query, rel+" "+value.Title)
				if idQuery.OK && value.BookID == idQuery.ID {
					score += 1000
				}
				if score == 0 {
					break
				}
			}
			safe := safeRoots[root.ID]
			if safe == nil {
				opened, err := os.OpenRoot(root.Physical)
				if err != nil {
					break
				}
				safe = opened
				safeRoots[root.ID] = safe
			}
			info, err := safe.Stat(filepath.FromSlash(rel))
			if err != nil || !info.Mode().IsRegular() {
				break
			}
			key := filepath.Clean(value.FilePath)
			if seen[key] {
				break
			}
			seen[key] = true
			result.Entries = append(result.Entries, folderEntry{Entry: folderbrowse.Entry{Name: filepath.Base(rel), Path: rel, Kind: "file", Size: value.Size, ModifiedAt: value.ModifiedAt, Format: value.Format}, Catalog: &value, RootID: root.ID, RootName: root.Name, Supported: scanner.IsSupportedPath(rel), score: score})
			break
		}
	}
	sortFolderEntries(result.Entries, r)
	return result, nil
}

func sortFolderEntries(entries []folderEntry, r *http.Request) {
	key := r.URL.Query().Get("sort")
	desc := r.URL.Query().Get("direction") == "desc"
	query := strings.TrimSpace(r.URL.Query().Get("q")) != ""
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if query && a.score != b.score {
			return a.score > b.score
		}
		if a.Kind != b.Kind {
			return a.Kind == "directory"
		}
		if key == "size" && a.Size != b.Size {
			if desc {
				return a.Size > b.Size
			}
			return a.Size < b.Size
		}
		if key == "modified" && a.ModifiedAt != b.ModifiedAt {
			if desc {
				return a.ModifiedAt > b.ModifiedAt
			}
			return a.ModifiedAt < b.ModifiedAt
		}
		left, right := a.Name, b.Name
		if left == right {
			left = a.RootID + "/" + a.Path
			right = b.RootID + "/" + b.Path
		}
		if desc {
			return folderbrowse.NaturalLess(right, left)
		}
		return folderbrowse.NaturalLess(left, right)
	})
}

func folderEntriesForRequest(r *http.Request) (folderPage, error) {
	if r.URL.Query().Get("scope") == "all" {
		return indexedFolderEntries(r)
	}
	return localFolderEntries(r)
}
func folderError(w http.ResponseWriter, err error) {
	if errors.Is(err, folderbrowse.ErrPath) || errors.Is(err, os.ErrPermission) {
		errorResponse(w, 403, "This folder is outside the approved roots or cannot be accessed.")
	} else if errors.Is(err, os.ErrNotExist) {
		errorResponse(w, 404, "This folder is unavailable. Check its mount or refresh the view.")
	} else {
		errorResponse(w, 500, "Unable to read this folder.")
	}
}
func getFolderEntriesHandler(w http.ResponseWriter, r *http.Request) {
	result, err := folderEntriesForRequest(r)
	if err != nil {
		folderError(w, err)
		return
	}
	limit := parseDashboardLimit(r, 100)
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	result.Total = len(result.Entries)
	if offset > result.Total {
		offset = result.Total
	}
	end := offset + limit
	if end > result.Total {
		end = result.Total
	}
	result.Entries = result.Entries[offset:end]
	result.Offset = offset
	result.Limit = limit
	result.HasMore = end < result.Total
	jsonResponse(w, 200, result)
}
func getFolderSelectionHandler(w http.ResponseWriter, r *http.Request) {
	result, err := folderEntriesForRequest(r)
	if err != nil {
		folderError(w, err)
		return
	}
	if result.Truncated || result.Unreadable > 0 {
		errorResponse(w, 409, "Choose a narrower folder before selecting all: some entries could not be listed.")
		return
	}
	ids := []int64{}
	seen := map[int64]bool{}
	files := 0
	for _, entry := range result.Entries {
		if entry.Catalog == nil || entry.Unavailable {
			continue
		}
		files++
		if !seen[entry.Catalog.BookID] {
			seen[entry.Catalog.BookID] = true
			ids = append(ids, entry.Catalog.BookID)
		}
	}
	jsonResponse(w, 200, map[string]any{"book_ids": ids, "file_count": files, "book_count": len(ids)})
}

type folderImportRequest struct {
	Root      string `json:"root"`
	Path      string `json:"path"`
	LibraryID int64  `json:"library_id"`
	Files     []struct {
		Root string `json:"root"`
		Path string `json:"path"`
	} `json:"files"`
}

func indexFolderHandler(w http.ResponseWriter, r *http.Request) {
	if !requirePermission(getUserFromContext(r.Context()), PermissionManageLibraries) {
		errorResponse(w, 403, "Permission denied")
		return
	}
	var req folderImportRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		errorResponse(w, 400, "Invalid import request")
		return
	}
	roots, libraries, err := approvedFolderRoots(r)
	if err != nil {
		errorResponse(w, 500, "Failed to load content roots")
		return
	}
	var library *folderLibrary
	for i := range libraries {
		if libraries[i].ID == req.LibraryID {
			library = &libraries[i]
		}
	}
	if library == nil {
		errorResponse(w, 400, "Choose a library for these files.")
		return
	}
	byID := map[string]folderbrowse.Root{}
	for _, root := range roots {
		byID[root.ID] = root
	}
	resolve := func(id, relative string) (string, error) {
		root, ok := byID[id]
		if !ok {
			return "", folderbrowse.ErrPath
		}
		absolute, err := folderbrowse.Resolve(root, relative)
		if err != nil {
			return "", err
		}
		for _, base := range library.Paths {
			real, err := filepath.EvalSymlinks(base)
			if err == nil && folderbrowse.Within(real, absolute) {
				return absolute, nil
			}
		}
		return "", fmt.Errorf("selected library does not include this location")
	}
	paths := []string{}
	seen := map[string]bool{}
	if len(req.Files) > 0 {
		if len(req.Files) > 2000 {
			errorResponse(w, 400, "Select at most 2000 files per indexing job.")
			return
		}
		for _, item := range req.Files {
			absolute, err := resolve(item.Root, item.Path)
			if err != nil {
				errorResponse(w, 400, "A selected file is outside this library or approved content roots.")
				return
			}
			info, err := os.Stat(absolute)
			if err != nil || !info.Mode().IsRegular() || !scanner.IsSupportedPath(absolute) {
				errorResponse(w, 400, "Select supported, available book files.")
				return
			}
			if !seen[absolute] {
				seen[absolute] = true
				paths = append(paths, absolute)
			}
		}
	} else {
		absolute, err := resolve(req.Root, req.Path)
		if err != nil {
			errorResponse(w, 400, "Choose a library that includes this approved folder.")
			return
		}
		info, err := os.Stat(absolute)
		if err != nil || !info.IsDir() {
			errorResponse(w, 400, "Choose an available folder.")
			return
		}
		paths = append(paths, absolute)
	}
	sort.Strings(paths)
	payload, _ := json.Marshal(map[string]any{"library_id": req.LibraryID, "paths": paths, "partial": true})
	hash := sha256.Sum256(payload)
	key := "folder_import:" + hex.EncodeToString(hash[:])
	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, 500, "Failed to queue indexing")
		return
	}
	defer tx.Rollback()
	result, err := tx.Exec(db.FolderImportSQL, "Index folder content: "+library.Name, string(payload), time.Now().Unix(), key)
	if err != nil {
		errorResponse(w, 500, "Failed to queue indexing")
		return
	}
	var id int64
	if n, _ := result.RowsAffected(); n > 0 {
		id, _ = result.LastInsertId()
	} else {
		if err := tx.QueryRow(db.FolderImportExistingSQL, key).Scan(&id); err != nil {
			errorResponse(w, 500, "Failed to find indexing job")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, 500, "Failed to queue indexing")
		return
	}
	signalLibraryScanWorker()
	job, err := loadAdminJob(id)
	if err != nil {
		errorResponse(w, 500, "Failed to load indexing job")
		return
	}
	jsonResponse(w, http.StatusAccepted, job)
}
