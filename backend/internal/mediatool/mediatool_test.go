package mediatool

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeMediaTool(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub test requires POSIX")
	}
	path := filepath.Join(t.TempDir(), "cryptorum-media")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake media tool: %v", err)
	}
	t.Setenv("CRYPTORUM_MEDIA_BIN", path)
	return path
}

func TestEbookMetaParsesJSONAndWritesCover(t *testing.T) {
	writeFakeMediaTool(t, `
if [ "$1" != "ebook-meta" ]; then exit 2; fi
if [ "${3:-}" = "--cover-out" ]; then
  printf '\211PNG\r\n\032\n' > "$4"
fi
printf '{"title":"Dune","authors":["Frank Herbert"],"publisher":"Chilton","pub_date":"1965","description":"Arrakis","tags":["Sci-Fi"],"isbn":"9780441172719","asin":"B0001","language":"en","series":"Dune","series_index":"1","has_cover":true}\n'
`)

	coverOut := filepath.Join(t.TempDir(), "cover.png")
	meta, err := EbookMeta(context.Background(), "/tmp/dune.mobi", coverOut)
	if err != nil {
		t.Fatalf("EbookMeta: %v", err)
	}
	if meta.Title != "Dune" || len(meta.Authors) != 1 || meta.Authors[0] != "Frank Herbert" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.Series != "Dune" || meta.SeriesIndex != "1" || !meta.HasCover {
		t.Fatalf("unexpected series/cover flags: %+v", meta)
	}
	raw, err := os.ReadFile(coverOut)
	if err != nil || len(raw) < 8 {
		t.Fatalf("expected cover bytes written, got len=%d err=%v", len(raw), err)
	}
}

func TestEbookConvertAndExtractText(t *testing.T) {
	writeFakeMediaTool(t, `
case "$1" in
  ebook-convert)
    printf 'converted:%s' "$2" > "$3"
    ;;
  ebook-extract-text)
    printf 'Plain text from %s' "$2"
    ;;
  *)
    echo "bad subcommand" >&2
    exit 1
    ;;
esac
`)

	outPath := filepath.Join(t.TempDir(), "out.epub")
	if err := EbookConvert(context.Background(), "/tmp/in.mobi", outPath); err != nil {
		t.Fatalf("EbookConvert: %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(got) != "converted:/tmp/in.mobi" {
		t.Fatalf("output = %q, want converted:/tmp/in.mobi", string(got))
	}

	text, err := EbookExtractText(context.Background(), "/tmp/in.mobi")
	if err != nil {
		t.Fatalf("EbookExtractText: %v", err)
	}
	if !strings.Contains(text, "Plain text from /tmp/in.mobi") {
		t.Fatalf("extracted text = %q", text)
	}
}

func TestImageThumbAndAudioProbe(t *testing.T) {
	writeFakeMediaTool(t, `
case "$1" in
  image-thumb)
    printf 'thumb:%s:%s:%s' "$4" "$5" "$7" > "$3"
    ;;
  audio-probe)
    if [ "${3:-}" = "--cover-out" ]; then
      printf '\211PNG\r\n\032\n' > "$4"
    fi
    printf '{"title":"Hail Mary","artists":["Andy Weir"],"album_artist":"Andy Weir","album":"Audiobook","publisher":"Audible","release_date":"2021","genre":"Audiobook","description":"Space","language":"en","isbn":"","asin":"B08GB58KD5","track_number":1,"disc_number":1,"duration_seconds":123.5,"show_title":"","episode_number":0,"published_at":"","chapters":[{"title":"Ch 1","start":0,"end":123.5}],"has_cover":true}\n'
    ;;
  *)
    exit 1
    ;;
esac
`)

	thumbOut := filepath.Join(t.TempDir(), "thumb.jpg")
	if err := ImageThumb(context.Background(), "/tmp/src.webp", thumbOut, 300, 300, 85); err != nil {
		t.Fatalf("ImageThumb: %v", err)
	}
	thumbRaw, err := os.ReadFile(thumbOut)
	if err != nil || string(thumbRaw) != "thumb:300:300:85" {
		t.Fatalf("thumb output = %q err=%v", string(thumbRaw), err)
	}

	coverOut := filepath.Join(t.TempDir(), "cover.png")
	probe, err := AudioProbe(context.Background(), "/tmp/book.m4b", coverOut)
	if err != nil {
		t.Fatalf("AudioProbe: %v", err)
	}
	if probe.Title != "Hail Mary" || probe.DurationSeconds != 123.5 || len(probe.Chapters) != 1 || !probe.HasCover {
		t.Fatalf("unexpected AudioProbe result: %+v", probe)
	}
	if raw, err := os.ReadFile(coverOut); err != nil || len(raw) < 8 {
		t.Fatalf("expected audio cover written, got len=%d err=%v", len(raw), err)
	}
}

func TestPdfMetaArchiveAndBatchClient(t *testing.T) {
	writeFakeMediaTool(t, `
if [ "$1" = "batch" ]; then
  while IFS= read -r line; do
    case "$line" in
      *'"op":"ping"'*)
        printf '{"ok":true,"text":"pong"}\n'
        ;;
      *'"op":"pdf-meta"'*)
        printf '{"ok":true,"pdf_meta":{"title":"Batch PDF","authors":["Ada"],"subject":"","publisher":"","description":"","pub_date":"2026-04-01","language":"en","page_count":42}}\n'
        ;;
      *'"op":"archive-list"'*)
        printf '{"ok":true,"archive_list":{"entries":["1.png","2.png"],"page_count":2}}\n'
        ;;
      *)
        printf '{"ok":false,"error":"unexpected"}\n'
        ;;
    esac
  done
  exit 0
fi
exit 1
`)

	client, err := NewBatchClient()
	if err != nil {
		t.Fatalf("NewBatchClient: %v", err)
	}
	defer client.Close()

	ctx := WithBatchClient(context.Background(), client)

	pdfMeta, err := PdfMeta(ctx, "/tmp/test.pdf")
	if err != nil {
		t.Fatalf("PdfMeta via batch: %v", err)
	}
	if pdfMeta.Title != "Batch PDF" || pdfMeta.PageCount != 42 {
		t.Fatalf("unexpected pdfMeta: %+v", pdfMeta)
	}

	listed, err := ArchiveList(ctx, "/tmp/test.cbt")
	if err != nil {
		t.Fatalf("ArchiveList via batch: %v", err)
	}
	if listed.PageCount != 2 || len(listed.Entries) != 2 {
		t.Fatalf("unexpected archive list: %+v", listed)
	}
}
