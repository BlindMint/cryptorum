package metadata

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"cryptorum/internal/coverprefs"
)

func TestExtractCBZMetadataUsesComicInfoFrontCover(t *testing.T) {
	red := pngBytes(t, color.NRGBA{R: 220, A: 255})
	blue := pngBytes(t, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 01.png": red,
		"Pages/Page 02.png": blue,
		"ComicInfo.xml": []byte(`<ComicInfo>
			<Title>ComicInfo Title</Title>
			<Pages>
				<Page Image="0" Type="Story" />
				<Page Image="1" Type="FrontCover" />
			</Pages>
		</ComicInfo>`),
	})

	meta, err := Extract(cbzPath)
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	if meta.Title != "ComicInfo Title" {
		t.Fatalf("expected ComicInfo title, got %q", meta.Title)
	}
	if meta.PageCount != 2 {
		t.Fatalf("expected 2 pages, got %d", meta.PageCount)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{B: 220, A: 255})
}

func TestExtractCBZMetadataParsesRomanComicInfoNumber(t *testing.T) {
	red := pngBytes(t, color.NRGBA{R: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 01.png": red,
		"ComicInfo.xml": []byte(`<ComicInfo>
			<Title>ComicInfo Title</Title>
			<Series>Test Series</Series>
			<Number>IV</Number>
		</ComicInfo>`),
	})

	meta, err := Extract(cbzPath)
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	if meta.SeriesNumber != 4 {
		t.Fatalf("expected series number 4, got %v", meta.SeriesNumber)
	}
	if meta.SeriesNumberDisplay != "IV" {
		t.Fatalf("expected series number display IV, got %q", meta.SeriesNumberDisplay)
	}
}

func TestExtractFilenameParsesRomanSeriesNumber(t *testing.T) {
	meta := ExtractFilename(filepath.Join(t.TempDir(), "Title - Test Series IV - Author.epub"))
	if meta.Title != "Title" {
		t.Fatalf("expected title Title, got %q", meta.Title)
	}
	if len(meta.Authors) != 1 || meta.Authors[0] != "Author" {
		t.Fatalf("expected author Author, got %#v", meta.Authors)
	}
	if meta.Series != "Test Series" {
		t.Fatalf("expected series Test Series, got %q", meta.Series)
	}
	if meta.SeriesNumber != 4 {
		t.Fatalf("expected series number 4, got %v", meta.SeriesNumber)
	}
	if meta.SeriesNumberDisplay != "IV" {
		t.Fatalf("expected series number display IV, got %q", meta.SeriesNumberDisplay)
	}
}

func TestExtractFilenameUsesTitleDashAuthor(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		title   string
		authors []string
		series  string
	}{
		{
			name:    "title then author",
			file:    "Nmap Network Scanning Official Nmap Project Guide to Network Discovery and Security Scanning - Gordon Lyon.pdf",
			title:   "Nmap Network Scanning Official Nmap Project Guide to Network Discovery and Security Scanning",
			authors: []string{"Gordon Lyon"},
		},
		{
			name:    "title with extra dash then author",
			file:    "AI Strategy and Security - A roadman for Secure, Responsible, and Resilient AI Adoption - Donnie W. Wendt.pdf",
			title:   "AI Strategy and Security - A roadman for Secure, Responsible, and Resilient AI Adoption",
			authors: []string{"Donnie W. Wendt"},
		},
		{
			name:   "series number then title",
			file:   "Series 01 - The Beginning.cbz",
			title:  "The Beginning",
			series: "Series",
		},
		{
			name:    "title in parentheses author without dash",
			file:    "Useful Book (Ada Lovelace).epub",
			title:   "Useful Book",
			authors: []string{"Ada Lovelace"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := ExtractFilename(filepath.Join(t.TempDir(), tt.file))
			if meta.Title != tt.title {
				t.Fatalf("title = %q, want %q", meta.Title, tt.title)
			}
			if tt.authors == nil {
				tt.authors = []string{}
			}
			if !sameAuthorsFold(meta.Authors, tt.authors) {
				t.Fatalf("authors = %#v, want %#v", meta.Authors, tt.authors)
			}
			if meta.Series != tt.series {
				t.Fatalf("series = %q, want %q", meta.Series, tt.series)
			}
		})
	}
}

func TestFilenameOrderCorrectionRepairsOnlyLegacyFields(t *testing.T) {
	path := "/books/Nmap Network Scanning - Gordon Lyon.pdf"

	newTitle, newAuthors, updateTitle, updateAuthors := FilenameOrderCorrection(
		path,
		"Gordon Lyon",
		[]string{"Nmap Network Scanning"},
	)
	if !updateTitle || newTitle != "Nmap Network Scanning" {
		t.Fatalf("title correction = %q update=%v, want Nmap Network Scanning true", newTitle, updateTitle)
	}
	if !updateAuthors || !sameAuthorsFold(newAuthors, []string{"Gordon Lyon"}) {
		t.Fatalf("author correction = %#v update=%v, want [Gordon Lyon] true", newAuthors, updateAuthors)
	}

	newTitle, newAuthors, updateTitle, updateAuthors = FilenameOrderCorrection(
		path,
		"Nmap Network Scanning",
		[]string{"Gordon Lyon"},
	)
	if updateTitle || updateAuthors || newTitle != "" || newAuthors != nil {
		t.Fatalf("already-correct metadata was rewritten: title=%q authors=%#v updateTitle=%v updateAuthors=%v", newTitle, newAuthors, updateTitle, updateAuthors)
	}

	newTitle, newAuthors, updateTitle, updateAuthors = FilenameOrderCorrection(
		path,
		"Gordon Lyon",
		[]string{"dlavieri"},
	)
	if !updateTitle || newTitle != "Nmap Network Scanning" {
		t.Fatalf("title-only correction = %q update=%v", newTitle, updateTitle)
	}
	if updateAuthors {
		t.Fatalf("updated authors %#v even though they no longer match the legacy parse", newAuthors)
	}
}

func TestFilenameOrderCorrectionLeavesSeriesTitleFilesAlone(t *testing.T) {
	path := "/books/Chess Evolution 1 - The Fundamentals.pdf"
	newTitle, newAuthors, updateTitle, updateAuthors := FilenameOrderCorrection(
		path,
		"The Fundamentals",
		[]string{"Chess Evolution 1"},
	)
	if updateTitle || updateAuthors || newTitle != "" || newAuthors != nil {
		t.Fatalf("series-title file rewritten: title=%q authors=%#v updateTitle=%v updateAuthors=%v", newTitle, newAuthors, updateTitle, updateAuthors)
	}
}

func TestExtractCBZMetadataPrefersNamedCoverImage(t *testing.T) {
	red := pngBytes(t, color.NRGBA{R: 220, A: 255})
	blue := pngBytes(t, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 001.png":  red,
		"ZZZ/front_cover.png": blue,
	})

	meta, err := Extract(cbzPath)
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{B: 220, A: 255})
}

func TestExtractCBZMetadataFallsBackToFirstPage(t *testing.T) {
	red := pngBytes(t, color.NRGBA{R: 220, A: 255})
	green := pngBytes(t, color.NRGBA{G: 220, A: 255})
	blue := pngBytes(t, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 10.png": blue,
		"Pages/Page 2.png":  green,
		"Pages/Page 1.png":  red,
	})

	meta, err := Extract(cbzPath)
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{R: 220, A: 255})
}

func TestExtractCBZMetadataCropsWideFirstPageFallbackRight(t *testing.T) {
	spread := splitColorPNGBytes(t, 8, 4, color.NRGBA{R: 220, A: 255}, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 1.png": spread,
	})

	meta, err := ExtractWithOptions(cbzPath, ExtractOptions{
		ComicSpreadFallbackSide: coverprefs.ComicSpreadFallbackRight,
	})
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{B: 220, A: 255})
	assertCoverDimensions(t, meta.CoverData, 4, 4)
}

func TestExtractCBZMetadataDoesNotCropWideFallbackWithoutOption(t *testing.T) {
	spread := splitColorPNGBytes(t, 8, 4, color.NRGBA{R: 220, A: 255}, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 1.png": spread,
	})

	meta, err := Extract(cbzPath)
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverDimensions(t, meta.CoverData, 8, 4)
}

func TestExtractCBZMetadataCropsWideFirstPageFallbackLeft(t *testing.T) {
	spread := splitColorPNGBytes(t, 8, 4, color.NRGBA{R: 220, A: 255}, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/Page 1.png": spread,
	})

	meta, err := ExtractWithOptions(cbzPath, ExtractOptions{
		ComicSpreadFallbackSide: coverprefs.ComicSpreadFallbackLeft,
	})
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{R: 220, A: 255})
	assertCoverDimensions(t, meta.CoverData, 4, 4)
}

func TestExtractCBZMetadataDoesNotCropNamedWideCover(t *testing.T) {
	spread := splitColorPNGBytes(t, 8, 4, color.NRGBA{R: 220, A: 255}, color.NRGBA{B: 220, A: 255})
	cbzPath := writeCBZ(t, map[string][]byte{
		"Pages/front_cover.png": spread,
	})

	meta, err := ExtractWithOptions(cbzPath, ExtractOptions{
		ComicSpreadFallbackSide: coverprefs.ComicSpreadFallbackRight,
	})
	if err != nil {
		t.Fatalf("extract metadata: %v", err)
	}
	assertCoverDimensions(t, meta.CoverData, 8, 4)
}

func pngBytes(t *testing.T, c color.NRGBA) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetNRGBA(x, y, c)
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return out.Bytes()
}

func splitColorPNGBytes(t *testing.T, width, height int, left, right color.NRGBA) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if x < width/2 {
				img.SetNRGBA(x, y, left)
			} else {
				img.SetNRGBA(x, y, right)
			}
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("encode split png: %v", err)
	}
	return out.Bytes()
}

func writeCBZ(t *testing.T, entries map[string][]byte) string {
	t.Helper()

	cbzPath := filepath.Join(t.TempDir(), "Comic.cbz")
	file, err := os.Create(cbzPath)
	if err != nil {
		t.Fatalf("create cbz: %v", err)
	}
	defer file.Close()

	writer := zip.NewWriter(file)
	for name, data := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create cbz entry %s: %v", name, err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatalf("write cbz entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close cbz: %v", err)
	}

	return cbzPath
}

func assertCoverColor(t *testing.T, data []byte, expected color.NRGBA) {
	t.Helper()
	if len(data) == 0 {
		t.Fatal("expected cover data")
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode cover data: %v", err)
	}
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	if got != expected {
		t.Fatalf("expected cover color %+v, got %+v", expected, got)
	}
}

func assertCoverDimensions(t *testing.T, data []byte, width, height int) {
	t.Helper()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode cover config: %v", err)
	}
	if cfg.Width != width || cfg.Height != height {
		t.Fatalf("expected cover dimensions %dx%d, got %dx%d", width, height, cfg.Width, cfg.Height)
	}
}

func TestExtractEPUB3MetadataAndSplitAuthors(t *testing.T) {
	coverBytes := pngBytes(t, color.NRGBA{G: 180, A: 255})
	containerXML := `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`
	opfXML := `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
    <dc:title>Dune</dc:title>
    <dc:creator opf:role="aut">Frank Herbert</dc:creator>
    <dc:creator opf:role="trl">Some Translator</dc:creator>
    <dc:subject>Science Fiction</dc:subject>
    <dc:subject>Classic</dc:subject>
    <dc:identifier opf:scheme="ISBN">urn:isbn:0441172717</dc:identifier>
    <meta property="belongs-to-collection">Dune Chronicles</meta>
    <meta property="group-position">1</meta>
  </metadata>
  <manifest>
    <item id="cov" href="Images/my%20cover.png" media-type="image/png" properties="cover-image"/>
  </manifest>
</package>`

	epubPath := filepath.Join(t.TempDir(), "dune.epub")
	f, err := os.Create(epubPath)
	if err != nil {
		t.Fatalf("create epub: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range map[string][]byte{
		"META-INF/container.xml":    []byte(containerXML),
		"OEBPS/content.opf":         []byte(opfXML),
		"OEBPS/Images/my cover.png": coverBytes,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	f.Close()

	meta, err := Extract(epubPath)
	if err != nil {
		t.Fatalf("Extract epub: %v", err)
	}
	if meta.Title != "Dune" {
		t.Fatalf("Title = %q, want Dune", meta.Title)
	}
	if len(meta.Authors) != 1 || meta.Authors[0] != "Frank Herbert" {
		t.Fatalf("Authors = %#v, want [Frank Herbert] (translator excluded)", meta.Authors)
	}
	if meta.ISBN != "0441172717" {
		t.Fatalf("ISBN = %q, want 0441172717", meta.ISBN)
	}
	if meta.Series != "Dune Chronicles" || meta.SeriesNumber != 1 {
		t.Fatalf("Series = %q #%v, want Dune Chronicles #1", meta.Series, meta.SeriesNumber)
	}
	if len(meta.Genres) != 2 {
		t.Fatalf("Genres = %#v, want 2 subjects", meta.Genres)
	}
	assertCoverColor(t, meta.CoverData, color.NRGBA{G: 180, A: 255})

	// splitAuthors + stripCalibreSortBrackets checks
	if got := splitAuthors("Tolkien, J.R.R."); len(got) != 1 || got[0] != "Tolkien, J.R.R." {
		t.Fatalf("splitAuthors(Last, First) = %#v", got)
	}
	if got := splitAuthors(stripCalibreSortBrackets("Jane Doe [Doe, Jane] & John Smith [Smith, John]")); len(got) != 2 || got[0] != "Jane Doe" || got[1] != "John Smith" {
		t.Fatalf("calibre ebook-meta authors = %#v", got)
	}
}
