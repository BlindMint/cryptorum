package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"cryptorum/internal/db"
	"cryptorum/internal/metaprotection"
)

func TestExtractBodyContentHandlesUnicodeCaseExpansion(t *testing.T) {
	// Turkish dotted capital 'İ' expands from 2 UTF-8 bytes to 3 bytes on strings.ToLower.
	htmlDoc := "<html><head><title>İİİİİİ</title></head><BODY class=\"main\"><p>Hello İ world</p></BODY></html>"
	got := extractBodyContent(htmlDoc)
	want := "<p>Hello İ world</p>"
	if got != want {
		t.Fatalf("extractBodyContent() = %q, want %q", got, want)
	}
}

func TestStripHTMLTagsPreservesInlineWordsAndDecodesEntities(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "inline drop cap and punctuation",
			input: `<p><span>T</span>he <em>un</em>believable <i>story</i>, continued.</p>`,
			want:  "The unbelievable story, continued.",
		},
		{
			name:  "named and numeric HTML entities",
			input: `<p>Wait&mdash;it&#8217;s &ldquo;fine&rdquo; &amp; &#x2014; done&nbsp;now.</p>`,
			want:  "Wait—it’s “fine” & — done now.",
		},
		{
			name:  "comments, quoted gt in attribute, and spaced script close",
			input: `<!-- hidden --><p><img alt="a > b" src="x.png"/>Alpha</p><script type="text/javascript">var x = 1;</script ><p>Beta</p>`,
			want:  "Alpha Beta",
		},
		{
			name:  "unicode prefix before script tag",
			input: `<p>İİİİ</p><style>body{color:red}</style><p>Safe</p>`,
			want:  "İİİİ Safe",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(strings.Fields(stripHTMLTags(tc.input)), " ")
			if got != tc.want {
				t.Fatalf("stripHTMLTags(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestResolveContainedPathUnescapesPercentEncodingAndIsHTMLMediaType(t *testing.T) {
	root := t.TempDir()
	got, err := resolveContainedPath(root, filepath.Join(root, "OEBPS"), "Chapter%201.xhtml")
	if err != nil {
		t.Fatalf("resolveContainedPath: %v", err)
	}
	want := filepath.Join(root, "OEBPS", "Chapter 1.xhtml")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	if !isHTMLMediaType("application/xhtml+xml") || !isHTMLMediaType("text/html; charset=utf-8") {
		t.Fatalf("expected XHTML/HTML media types to be accepted")
	}
	if isHTMLMediaType("image/svg+xml") || isHTMLMediaType("application/x-dtbncx+xml") {
		t.Fatalf("expected SVG/NCX media types not to be classified as HTML")
	}
}

func TestOpenLibraryFlexibleStringAndBookBrainzTableParsing(t *testing.T) {
	rawJSON := `{"docs":[{"title":"Dune","publish_date":["1965","1990"],"number_of_pages_median":412},{"title":"Legacy","publish_date":"1984","number_of_pages":328}]}`
	var parsed struct {
		Docs []OpenLibraryResponse `json:"docs"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("json.Unmarshal OpenLibraryResponse: %v", err)
	}
	if len(parsed.Docs) != 2 || string(parsed.Docs[0].PublishDate) != "1965" || parsed.Docs[0].NumberOfPagesMedian != 412 {
		t.Fatalf("unexpected Open Library doc[0]: %+v", parsed.Docs[0])
	}
	if string(parsed.Docs[1].PublishDate) != "1984" || parsed.Docs[1].NumberOfPages != 328 {
		t.Fatalf("unexpected Open Library doc[1]: %+v", parsed.Docs[1])
	}

	tableHTML := `<table><tr><td>Edition</td><td>Dune by Frank Herbert</td><td>Arrakis</td></tr></table>`
	lines := htmlToLines(tableHTML)
	if len(lines) == 0 {
		t.Fatalf("expected htmlToLines to produce rows")
	}
	cols := splitTableColumns(lines[0])
	if len(cols) < 2 || cols[0] != "Edition" || cols[1] != "Dune by Frank Herbert" {
		t.Fatalf("BookBrainz table columns = %#v, want [Edition, Dune by Frank Herbert, ...]", cols)
	}
}

func TestScoreMetadataCandidatePrefersExactISBNAndASIN(t *testing.T) {
	exactISBN := scoreMetadataCandidate("9780441172719", MetadataCandidate{ISBN: "9780441172719"})
	partialISBN := scoreMetadataCandidate("dune 9780441172719", MetadataCandidate{ISBN: "9780441172719"})
	if exactISBN <= partialISBN {
		t.Fatalf("expected exact ISBN score (%v) > partial ISBN score (%v)", exactISBN, partialISBN)
	}

	exactASIN := scoreMetadataCandidate("B000123456", MetadataCandidate{ASIN: "B000123456"})
	partialASIN := scoreMetadataCandidate("book B000123456", MetadataCandidate{ASIN: "B000123456"})
	if exactASIN <= partialASIN {
		t.Fatalf("expected exact ASIN score (%v) > partial ASIN score (%v)", exactASIN, partialASIN)
	}
}

func TestCanonicalAuthorDisplayPreservesGenerationalSuffixesAndAcronyms(t *testing.T) {
	tests := map[string]string{
		"Martin Luther King, Jr.": "Martin Luther King, Jr.",
		"John Smith, Sr.":         "John Smith, Sr.",
		"John Smith, III":         "John Smith, III",
		"John Smith Jr":           "John Smith, Jr.",
		"MIT Press":               "MIT Press",
		"DC Comics":               "DC Comics",
		"BBC":                     "BBC",
		"JRR Tolkien":             "J. R. R. Tolkien",
		"JP Cooper":               "J. P. Cooper",
		"Sr. Mary Catherine":      "Sr. Mary Catherine",
	}

	for input, want := range tests {
		if got := canonicalAuthorDisplay(input); got != want {
			t.Fatalf("canonicalAuthorDisplay(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestUpdateBookHandlerValidationAndUnsortedTagsNoSpuriousLock(t *testing.T) {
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
		`INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Books', 1)`,
		`INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (1, 1, 100, 100, 1)`,
		`INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (1, 1, '/books/dune.epub', 'epub', 100, 'h1', 100, 1)`,
		`INSERT INTO book_metadata (book_id, title, authors, tags, genres, locked_fields, owner_user_id) VALUES (1, 'Dune', '["Frank Herbert"]', '["Zeta","Alpha"]', '[]', '[]', 1)`,
	} {
		if _, err := testDB.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	sendPut := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/books/1", strings.NewReader(body))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("bookID", "1")
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
		rec := httptest.NewRecorder()
		updateBookHandler(rec, req)
		return rec
	}

	if rec := sendPut(`{"title":"Dune","rating":15}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range rating status = %d, want 400", rec.Code)
	}
	if rec := sendPut(`{"title":"Dune","page_count":-5}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("negative page_count status = %d, want 400", rec.Code)
	}
	if rec := sendPut(`{"title":"Dune","status":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status code = %d, want 400", rec.Code)
	}

	// Editing only publisher on a book with unsorted tags must NOT lock 'tags'.
	if rec := sendPut(`{"title":"Dune","authors":["Frank Herbert"],"publisher":"Chilton","tags":["Zeta","Alpha"]}`); rec.Code != http.StatusOK {
		t.Fatalf("valid update status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	var lockedRaw string
	if err := testDB.QueryRow(`SELECT COALESCE(locked_fields, '[]') FROM book_metadata WHERE book_id = 1`).Scan(&lockedRaw); err != nil {
		t.Fatalf("query locked_fields: %v", err)
	}
	locked := metaprotection.ParseLocked(lockedRaw)
	if !locked[metaprotection.FieldPublisher] {
		t.Fatalf("expected publisher to be locked, got %v", lockedRaw)
	}
	if locked[metaprotection.FieldTags] {
		t.Fatalf("untouched unsorted tags were spuriously locked: %v", lockedRaw)
	}
}
