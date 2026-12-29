package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cryptorum/internal/config"
)

func writeMinimalTestEPUB(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create epub: %v", err)
	}
	zw := zip.NewWriter(f)
	files := map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
		"OEBPS/content.opf":      `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Direct EPUB</dc:title><dc:creator>Test Author</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/><item id="css" href="styles.css" media-type="text/css"/></manifest><spine><itemref idref="ch1"/></spine></package>`,
		"OEBPS/styles.css":       `p { margin-bottom: 1em; }`,
		"OEBPS/ch1.xhtml":        `<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><body><h1>Chapter One</h1><p>Direct passthrough works without Calibre.</p></body></html>`,
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func TestEnsureProcessedTextBookDirectEPUBFastPath(t *testing.T) {
	tempDir := t.TempDir()
	prevConfig := appConfig
	appConfig = &config.Config{
		Server: config.ServerConfig{DataPath: tempDir},
	}
	t.Cleanup(func() { appConfig = prevConfig })

	// Point CRYPTORUM_MEDIA_BIN to a nonexistent path to prove EPUB fast-path
	// succeeds with zero external tool invocations.
	t.Setenv("CRYPTORUM_MEDIA_BIN", filepath.Join(tempDir, "missing-tool"))

	epubPath := filepath.Join(tempDir, "direct.epub")
	writeMinimalTestEPUB(t, epubPath)

	res, err := ensureProcessedTextBook("42", epubPath, "epub")
	if err != nil {
		t.Fatalf("ensureProcessedTextBook(epub): %v", err)
	}
	if !strings.Contains(res.HTMLContent, "Direct passthrough works without Calibre.") {
		t.Fatalf("unexpected HTMLContent: %q", res.HTMLContent)
	}
	if !strings.Contains(res.PlainText, "Direct passthrough works without Calibre.") {
		t.Fatalf("unexpected PlainText: %q", res.PlainText)
	}
	if res.Metadata.Title != "Direct EPUB" {
		t.Fatalf("Metadata.Title = %q, want Direct EPUB", res.Metadata.Title)
	}
	if _, err := os.Stat(res.EPUBPath); err != nil {
		t.Fatalf("expected cached canonical EPUB at %q: %v", res.EPUBPath, err)
	}
}
