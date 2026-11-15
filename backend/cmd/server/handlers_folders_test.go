package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cryptorum/internal/config"
)

func setupFolderTest(t *testing.T) (string, string) {
	setupDashboardHandlerTestDB(t)
	base := t.TempDir()
	content := filepath.Join(base, "content")
	outside := filepath.Join(base, "private")
	_ = os.MkdirAll(content, 0755)
	_ = os.MkdirAll(outside, 0755)
	_ = os.MkdirAll(filepath.Join(content, "Author", "Empty"), 0755)
	for _, name := range []string{"Author/01 - Correct.epub", "Author/01 - Correct.pdf", "Author/02 - Unindexed.txt", "Author/image.png"} {
		if err := os.WriteFile(filepath.Join(content, name), []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(outside, "secret.epub"), []byte("private"), 0600)
	_ = os.Symlink(outside, filepath.Join(content, "escape"))
	previous := appConfig
	appConfig = &config.Config{Server: config.ServerConfig{DataPath: outside}, Folders: config.FoldersConfig{Roots: []config.FolderRoot{{Name: "Media", Path: content}}}}
	t.Cleanup(func() { appConfig = previous })
	mustExec(t, `INSERT INTO library_path (library_id,path) VALUES (1,?)`, content)
	mustExec(t, `UPDATE book_file SET path=?,format='epub' WHERE id=1`, filepath.Join(content, "Author/01 - Correct.epub"))
	mustExec(t, `INSERT INTO book_file (id,book_id,path,format,size,hash,last_modified,owner_user_id) VALUES (10,1,?,'pdf',7,'pdf',1,1)`, filepath.Join(content, "Author/01 - Correct.pdf"))
	mustExec(t, `UPDATE book_metadata SET title='Incorrect metadata title' WHERE book_id=1`)
	roots, _, err := approvedFolderRoots(requestWithUser("/", &AppUser{ID: 1}))
	if err != nil || len(roots) != 1 {
		t.Fatalf("roots: %+v %v", roots, err)
	}
	return content, roots[0].ID
}
func folderRequest(url string) *http.Request {
	return requestWithUser(url, &AppUser{ID: 1, IsAdmin: true})
}
func TestFoldersMatchFilesAndDeduplicateBookSelection(t *testing.T) {
	_, root := setupFolderTest(t)
	rec := httptest.NewRecorder()
	getFolderEntriesHandler(rec, folderRequest("/api/folders/entries?root="+root+"&path=Author"))
	if rec.Code != 200 {
		t.Fatalf("entries %d %s", rec.Code, rec.Body.String())
	}
	var result folderPage
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 5 {
		t.Fatalf("entries=%+v", result)
	}
	indexed, unindexed, unsupported, dirs := 0, 0, 0, 0
	for _, entry := range result.Entries {
		if entry.Kind == "directory" {
			dirs++
			continue
		}
		if entry.Catalog != nil {
			indexed++
			if entry.Catalog.BookID != 1 {
				t.Fatal("wrong book mapping")
			}
		} else if entry.Supported {
			unindexed++
		} else {
			unsupported++
		}
	}
	if indexed != 2 || unindexed != 1 || unsupported != 1 || dirs != 1 {
		t.Fatalf("counts=%d %d %d %d", indexed, unindexed, unsupported, dirs)
	}
	rec = httptest.NewRecorder()
	getFolderSelectionHandler(rec, folderRequest("/api/folders/selection?root="+root+"&path=Author"))
	var selection struct {
		BookIDs   []int64 `json:"book_ids"`
		FileCount int     `json:"file_count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &selection)
	if rec.Code != 200 || selection.FileCount != 2 || len(selection.BookIDs) != 1 || selection.BookIDs[0] != 1 {
		t.Fatalf("selection=%d %s", rec.Code, rec.Body.String())
	}
}
func TestFoldersBoundarySymlinkAndPickerRules(t *testing.T) {
	content, root := setupFolderTest(t)
	for _, path := range []string{"../private", "/etc", "escape"} {
		req := folderRequest("/api/folders/entries?root=" + root)
		query := req.URL.Query()
		query.Set("path", path)
		req.URL.RawQuery = query.Encode()
		rec := httptest.NewRecorder()
		getFolderEntriesHandler(rec, req)
		if rec.Code == 200 {
			t.Fatalf("accepted %s", path)
		}
	}
	rec := httptest.NewRecorder()
	getDirectoriesHandler(rec, folderRequest("/api/directories?path="+content+"-private"))
	if rec.Code != 403 {
		t.Fatalf("picker prefix escape: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	getDirectoriesHandler(rec, folderRequest("/api/directories?path=/"))
	if strings.Contains(rec.Body.String(), "private") || strings.Contains(rec.Body.String(), "/data") {
		t.Fatalf("picker exposed internal paths: %s", rec.Body.String())
	}
	mustExec(t, `INSERT INTO book_file (id,book_id,path,format,size,hash,last_modified) VALUES (11,1,?,'epub',7,'outside',1)`, filepath.Join(content, "escape", "secret.epub"))
	rec = httptest.NewRecorder()
	getFolderEntriesHandler(rec, folderRequest("/api/folders/entries?scope=all&q=secret"))
	var page folderPage
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if rec.Code != 200 || len(page.Entries) != 0 {
		t.Fatalf("finder escaped root: %d %s", rec.Code, rec.Body.String())
	}
}
func TestFolderFinderPagingAndScope(t *testing.T) {
	_, root := setupFolderTest(t)
	rec := httptest.NewRecorder()
	getFolderEntriesHandler(rec, folderRequest("/api/folders/entries?scope=all&q=crrct&limit=1"))
	var page folderPage
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if rec.Code != 200 || page.Total != 2 || len(page.Entries) != 1 || !page.HasMore {
		t.Fatalf("finder: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	getFolderEntriesHandler(rec, folderRequest("/api/folders/entries?root="+root+"&recursive=1&q=Unindexed"))
	page = folderPage{}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if rec.Code != 200 || page.Total != 1 || page.Entries[0].Catalog != nil {
		t.Fatalf("recursive unindexed: %s", rec.Body.String())
	}
}
func TestFolderIndexingUsesExistingPartialScanJobs(t *testing.T) {
	content, root := setupFolderTest(t)
	previous := scanShutdown.Load()
	scanShutdown.Store(true)
	t.Cleanup(func() { scanShutdown.Store(previous) })
	body := `{"root":"` + root + `","path":"Author","library_id":1}`
	req := httptest.NewRequest(http.MethodPost, "/api/folders/index", strings.NewReader(body))
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	rec := httptest.NewRecorder()
	indexFolderHandler(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("index: %d %s", rec.Code, rec.Body.String())
	}
	var job AdminJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Partial bool     `json:"partial"`
		Paths   []string `json:"paths"`
	}
	_ = json.Unmarshal(job.Payload, &payload)
	if !payload.Partial || len(payload.Paths) != 1 || payload.Paths[0] != filepath.Join(content, "Author") {
		t.Fatalf("wrong scan scope: %s", job.Payload)
	}
	bad := `{"root":"` + root + `","path":"../private","library_id":1}`
	req = httptest.NewRequest(http.MethodPost, "/api/folders/index", strings.NewReader(bad))
	req = req.WithContext(authContextWithUser(context.Background(), &AppUser{ID: 1, IsAdmin: true}))
	rec = httptest.NewRecorder()
	indexFolderHandler(rec, req)
	if rec.Code != 400 {
		t.Fatalf("index escape: %d", rec.Code)
	}
}

func TestFolderSelectedFileIndexingValidationAndDedupe(t *testing.T) {
	content, root := setupFolderTest(t)
	previous := scanShutdown.Load()
	scanShutdown.Store(true)
	t.Cleanup(func() { scanShutdown.Store(previous) })
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/folders/index", strings.NewReader(body))
		req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
		rec := httptest.NewRecorder()
		indexFolderHandler(rec, req)
		return rec
	}
	body := `{"library_id":1,"files":[{"root":"` + root + `","path":"Author/02 - Unindexed.txt"},{"root":"` + root + `","path":"Author/02 - Unindexed.txt"}]}`
	var firstID int64
	for attempt := 0; attempt < 2; attempt++ {
		rec := post(body)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("index %d %s", rec.Code, rec.Body.String())
		}
		var job AdminJob
		_ = json.Unmarshal(rec.Body.Bytes(), &job)
		var payload struct {
			Partial bool     `json:"partial"`
			Paths   []string `json:"paths"`
		}
		_ = json.Unmarshal(job.Payload, &payload)
		if !payload.Partial || len(payload.Paths) != 1 || payload.Paths[0] != filepath.Join(content, "Author/02 - Unindexed.txt") {
			t.Fatalf("payload %s", job.Payload)
		}
		if attempt == 0 {
			firstID = job.ID
		} else if job.ID != firstID {
			t.Fatal("duplicate active indexing job")
		}
	}
	for _, name := range []string{"Author/image.png", "Author/Empty", "escape/secret.epub", "../private/secret.epub"} {
		rec := post(`{"library_id":1,"files":[{"root":"` + root + `","path":"` + name + `"}]}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("accepted invalid file %q: %d", name, rec.Code)
		}
	}
	mustExec(t, `DELETE FROM library_path WHERE library_id=1`)
	mustExec(t, `INSERT INTO library_path (library_id,path) VALUES (1,?)`, filepath.Join(content, "Author/Empty"))
	if rec := post(body); rec.Code != http.StatusBadRequest {
		t.Fatalf("accepted file outside target library: %d", rec.Code)
	}
}

func TestFolderSelectionIncludesEntriesBeyondRequestedPage(t *testing.T) {
	_, root := setupFolderTest(t)
	rec := httptest.NewRecorder()
	getFolderSelectionHandler(rec, folderRequest("/api/folders/selection?root="+root+"&path=Author&limit=1&offset=1"))
	var selection struct {
		FileCount int `json:"file_count"`
		BookCount int `json:"book_count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &selection)
	if rec.Code != 200 || selection.FileCount != 2 || selection.BookCount != 1 {
		t.Fatalf("partial selection: %s", rec.Body.String())
	}
}

func TestFolderRootLabelsUseDirectoryNames(t *testing.T) {
	content, _ := setupFolderTest(t)
	appConfig.Folders.Roots = nil
	mustExec(t, `UPDATE library SET name='Comics' WHERE id=1`)
	mustExec(t, `DELETE FROM library_path`)
	want := map[string]string{}
	for _, name := range []string{"DC_Comics", "Marvel Comics", "Other_Comics"} {
		directory := filepath.Join(content, name)
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		mustExec(t, `INSERT INTO library_path (library_id,path) VALUES (1,?)`, directory)
		want[directory] = strings.ReplaceAll(name, "_", " ")
	}
	roots, _, err := approvedFolderRoots(folderRequest("/api/folders/roots"))
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if name, ok := want[root.Path]; ok {
			if root.Name != name {
				t.Errorf("root %s: got %q, want %q", root.Path, root.Name, name)
			}
			delete(want, root.Path)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing roots: %v", want)
	}
	appConfig.Folders.Roots = []config.FolderRoot{{Name: "My_Comics", Path: filepath.Join(content, "DC_Comics")}}
	roots, _, err = approvedFolderRoots(folderRequest("/api/folders/roots"))
	if err != nil || len(roots) != 1 || roots[0].Name != "My_Comics" {
		t.Fatalf("explicit label changed: %+v %v", roots, err)
	}
}
