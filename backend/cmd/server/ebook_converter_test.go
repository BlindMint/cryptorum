package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteHTMLResourcePathsInternalLinks(t *testing.T) {
	fileAnchors := map[string]string{
		"OEBPS/toc.xhtml": "spine-section-1",
		"OEBPS/The_Ultimate-nged_the_World_split_037.html": "spine-section-39",
		"OEBPS/chapter 2.xhtml":                            "spine-section-40",
	}

	input := strings.Join([]string{
		`<p><a href="The_Ultimate-nged_the_World_split_037.html#filepos711423">Chapter 15 The Aftermath</a></p>`,
		`<p><a href="The_Ultimate-nged_the_World_split_037.html">Chapter 15 No Fragment</a></p>`,
		`<p><a href="chapter%202.xhtml">Chapter 2 Encoded</a></p>`,
		`<p><a href="#local-anchor">Local Anchor</a></p>`,
		`<p><a href="https://example.com/ref">External</a></p>`,
		`<img src="images/00017.jpg" alt="" />`,
	}, "\n")

	rewritten := sanitizeContinuousHTML(rewriteHTMLResourcePaths(input, "10936", "OEBPS", fileAnchors))

	if strings.Contains(rewritten, "/continuous/media/OEBPS/The_Ultimate-nged_the_World_split_037.html") {
		t.Fatalf("internal HTML link with fragment was rewritten to /continuous/media/: %s", rewritten)
	}
	if !strings.Contains(rewritten, `href="#filepos711423"`) {
		t.Fatalf("expected fragment link href=\"#filepos711423\", got: %s", rewritten)
	}
	if !strings.Contains(rewritten, `href="#spine-section-39"`) {
		t.Fatalf("expected spine anchor link href=\"#spine-section-39\", got: %s", rewritten)
	}
	if !strings.Contains(rewritten, `href="#spine-section-40"`) {
		t.Fatalf("expected URL-encoded spine anchor link href=\"#spine-section-40\", got: %s", rewritten)
	}
	if !strings.Contains(rewritten, `href="#local-anchor"`) {
		t.Fatalf("expected local anchor link preserved, got: %s", rewritten)
	}
	if !strings.Contains(rewritten, `href="https://example.com/ref"`) {
		t.Fatalf("expected external link preserved, got: %s", rewritten)
	}
	if !strings.Contains(rewritten, `src="/api/books/10936/continuous/media/OEBPS/images/00017.jpg"`) {
		t.Fatalf("expected image src rewritten to /continuous/media/, got: %s", rewritten)
	}
}

func TestAggregateSpineContentRewritesForwardTOCLinks(t *testing.T) {
	dir := t.TempDir()
	oebps := filepath.Join(dir, "OEBPS")
	if err := os.MkdirAll(oebps, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	tocHTML := `<html><body><p><a href="ch15.xhtml#filepos711423">Ch 15 frag</a> <a href="ch15.xhtml">Ch 15 whole</a></p></body></html>`
	ch15HTML := `<html><body><h1 id="filepos711423">Chapter 15: The Aftermath</h1><p>Body text.</p></body></html>`

	if err := os.WriteFile(filepath.Join(oebps, "toc.xhtml"), []byte(tocHTML), 0o600); err != nil {
		t.Fatalf("write toc: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oebps, "ch15.xhtml"), []byte(ch15HTML), 0o600); err != nil {
		t.Fatalf("write ch15: %v", err)
	}

	pkg := &OPFDocument{}
	pkg.Manifest.Items = []ManifestItem{
		{ID: "toc", Href: "toc.xhtml", MediaType: "application/xhtml+xml"},
		{ID: "ch15", Href: "ch15.xhtml", MediaType: "application/xhtml+xml"},
	}
	pkg.Spine.ItemRefs = []ItemRef{
		{IDRef: "toc"},
		{IDRef: "ch15"},
	}

	htmlOut, _, anchors, err := aggregateSpineContent(dir, filepath.Join(oebps, "content.opf"), pkg, "10936")
	if err != nil {
		t.Fatalf("aggregateSpineContent failed: %v", err)
	}
	if anchors["OEBPS/ch15.xhtml"] != "spine-section-2" {
		t.Fatalf("expected ch15 anchor spine-section-2, got %+v", anchors)
	}
	if !strings.Contains(htmlOut, `href="#filepos711423"`) {
		t.Fatalf("expected forward fragment link in combined HTML, got: %s", htmlOut)
	}
	if !strings.Contains(htmlOut, `href="#spine-section-2"`) {
		t.Fatalf("expected forward whole-file link to #spine-section-2 in combined HTML, got: %s", htmlOut)
	}
	if strings.Contains(htmlOut, "/continuous/media/") {
		t.Fatalf("unexpected /continuous/media/ link in combined HTML: %s", htmlOut)
	}
}

func TestAppendContinuousFileIDPreservesFragment(t *testing.T) {
	in := `<img src="/api/books/10936/continuous/media/images/00017.jpg" /><a href="/api/books/10936/continuous/media/ch15.html#filepos711423">Ch15</a>`
	got := appendContinuousFileID(in, "10936", "10921")
	if !strings.Contains(got, `/api/books/10936/continuous/media/images/00017.jpg?file_id=10921`) {
		t.Fatalf("expected file_id appended to image src, got: %s", got)
	}
	if !strings.Contains(got, `/api/books/10936/continuous/media/ch15.html?file_id=10921#filepos711423`) {
		t.Fatalf("expected file_id inserted before fragment, got: %s", got)
	}
}
