package metadata

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cryptorum/internal/comicarchive"
	"cryptorum/internal/coverprefs"
	"cryptorum/internal/filenameinfo"
	"cryptorum/internal/mediatool"
	"cryptorum/internal/seriesnum"
)

const comicSpreadFallbackAspectThreshold = 1.25

// BookMetadata represents extracted book metadata
type BookMetadata struct {
	Title               string   `json:"title"`
	Authors             []string `json:"authors"`
	Series              string   `json:"series"`
	SeriesNumber        float64  `json:"series_number,omitempty"`
	SeriesNumberDisplay string   `json:"series_number_display,omitempty"`
	Publisher           string   `json:"publisher"`
	PubDate             string   `json:"pub_date"`
	Description         string   `json:"description"`
	Rating              float64  `json:"rating,omitempty"`
	Genres              []string `json:"genres"`
	ISBN                string   `json:"isbn"`
	ASIN                string   `json:"asin,omitempty"`
	CoverData           []byte   `json:"-"` // Cover image data
	PageCount           int      `json:"page_count,omitempty"`
	Language            string   `json:"language,omitempty"`
	Source              string   `json:"-"`
}

type ExtractOptions struct {
	ComicSpreadFallbackSide string
}

// Extract extracts metadata from a book file based on its format
func Extract(filePath string) (*BookMetadata, error) {
	return ExtractWithOptions(filePath, ExtractOptions{})
}

// ExtractWithOptions extracts metadata from a book file with caller-provided extraction options.
func ExtractWithOptions(filePath string, options ExtractOptions) (*BookMetadata, error) {
	return ExtractWithContext(context.Background(), filePath, options)
}

// ExtractWithContext extracts metadata using ctx (which may carry a persistent mediatool.BatchClient).
func ExtractWithContext(ctx context.Context, filePath string, options ExtractOptions) (*BookMetadata, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext != "" {
		ext = ext[1:] // Remove dot
	}

	switch ext {
	case "epub":
		return extractEPUBMetadata(filePath)
	case "pdf":
		return extractPDFMetadata(ctx, filePath)
	case "cbz", "cbr", "cb7", "cbt":
		return extractCBXMetadata(ctx, filePath, options)
	case "mp3", "m4a", "m4b", "flac", "ogg", "opus", "wav":
		return extractAudioMetadata(ctx, filePath)
	case "mobi", "azw3", "fb2", "rtf", "docx", "odt":
		return extractMediaToolEbookMetadata(ctx, filePath)
	default:
		return extractFromFilename(filePath), nil
	}
}

// ExtractFilename exposes the filename fallback parser for guarded metadata repair.
func ExtractFilename(filePath string) *BookMetadata {
	return extractFromFilename(filePath)
}

// EPUB metadata extraction
type opfPackage struct {
	XMLName  xml.Name    `xml:"package"`
	Metadata opfMetadata `xml:"metadata"`
	Manifest opfManifest `xml:"manifest"`
}

type epubContainerXML struct {
	Rootfiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

type opfMetadata struct {
	Title       []opfIdentifier `xml:"title"`
	Creator     []opfCreator    `xml:"creator"`
	Publisher   []opfIdentifier `xml:"publisher"`
	Description []opfIdentifier `xml:"description"`
	Date        []opfIdentifier `xml:"date"`
	Language    []opfIdentifier `xml:"language"`
	Subject     []opfIdentifier `xml:"subject"`
	ISBN        []opfIdentifier `xml:"identifier"`
	CoverImage  []opfMeta       `xml:"meta"`
}

type opfIdentifier struct {
	ID     string `xml:"id,attr"`
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}

type opfCreator struct {
	ID    string `xml:"id,attr"`
	Role  string `xml:"role,attr"`
	Value string `xml:",chardata"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	Value    string `xml:",chardata"`
}

type opfManifest struct {
	Items []opfItem `xml:"item"`
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

func resolveEPUBOPFPath(reader *zip.ReadCloser) (string, string) {
	if containerData := readZipEntry(reader, "META-INF/container.xml"); len(containerData) > 0 {
		var container epubContainerXML
		if err := xml.Unmarshal(containerData, &container); err == nil {
			for _, rf := range container.Rootfiles {
				candidate := strings.TrimSpace(rf.FullPath)
				if unescaped, err := url.PathUnescape(candidate); err == nil {
					candidate = unescaped
				}
				candidate = path.Clean(strings.TrimPrefix(candidate, "/"))
				if candidate != "" && candidate != "." {
					for _, f := range reader.File {
						if f.Name == candidate || strings.EqualFold(f.Name, candidate) {
							dir := path.Dir(f.Name)
							if dir == "." {
								dir = ""
							}
							return f.Name, dir
						}
					}
				}
			}
		}
	}

	for _, f := range reader.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".opf") && !strings.Contains(f.Name, "__") {
			dir := path.Dir(f.Name)
			if dir == "." {
				dir = ""
			}
			return f.Name, dir
		}
	}
	return "", ""
}

func resolveEPUBManifestPath(opfDir, href string) string {
	href = strings.TrimSpace(href)
	if unescaped, err := url.PathUnescape(href); err == nil {
		href = unescaped
	}
	if opfDir == "" || opfDir == "." {
		return path.Clean(strings.TrimPrefix(href, "/"))
	}
	return path.Clean(path.Join(opfDir, href))
}

func extractISBNFromIdentifier(raw, scheme string) string {
	cleaned := strings.TrimSpace(raw)
	lower := strings.ToLower(cleaned)
	for _, prefix := range []string{"urn:isbn:", "isbn:"} {
		if strings.HasPrefix(lower, prefix) {
			cleaned = strings.TrimSpace(cleaned[len(prefix):])
			break
		}
	}
	digits := strings.Builder{}
	for _, r := range strings.ToUpper(cleaned) {
		if (r >= '0' && r <= '9') || r == 'X' {
			digits.WriteRune(r)
		}
	}
	norm := digits.String()
	if len(norm) == 13 && (strings.HasPrefix(norm, "978") || strings.HasPrefix(norm, "979")) {
		return norm
	}
	if len(norm) == 10 && strings.Contains(scheme, "isbn") {
		return norm
	}
	return ""
}

func extractEPUBMetadata(filePath string) (*BookMetadata, error) {
	metadata := &BookMetadata{
		Authors: []string{},
		Genres:  []string{},
	}

	// Open EPUB as ZIP
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open EPUB: %w", err)
	}
	defer reader.Close()

	// Find and parse OPF file via META-INF/container.xml with fallback to *.opf
	opfPath, opfDir := resolveEPUBOPFPath(reader)
	if opfPath == "" {
		slog.Debug("No OPF file found in EPUB", "path", filePath)
		return extractFromFilename(filePath), nil
	}

	// Read OPF file
	var opfContent []byte
	for _, f := range reader.File {
		if f.Name == opfPath {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("failed to open OPF: %w", err)
			}
			opfContent, err = io.ReadAll(io.LimitReader(rc, 16<<20))
			rc.Close()
			if err != nil {
				return nil, fmt.Errorf("failed to read OPF: %w", err)
			}
			break
		}
	}

	// Parse OPF XML
	var pkg opfPackage
	if err := xml.Unmarshal(opfContent, &pkg); err != nil {
		slog.Debug("Failed to parse OPF", "error", err)
		return extractFromFilename(filePath), nil
	}

	// Extract metadata
	if len(pkg.Metadata.Title) > 0 {
		metadata.Title = strings.TrimSpace(pkg.Metadata.Title[0].Value)
	}

	// Collect EPUB 3 refines roles (e.g., <meta refines="#c1" property="role">trl</meta>)
	refinedRoles := map[string]string{}
	for _, meta := range pkg.Metadata.CoverImage {
		prop := strings.ToLower(strings.TrimSpace(meta.Property))
		ref := strings.TrimPrefix(strings.TrimSpace(meta.Refines), "#")
		if prop == "role" && ref != "" {
			refinedRoles[ref] = strings.ToLower(strings.TrimSpace(meta.Value))
		}
	}

	var primaryAuthors []string
	var allCreators []string
	for _, creator := range pkg.Metadata.Creator {
		val := strings.TrimSpace(creator.Value)
		if val == "" {
			continue
		}
		allCreators = append(allCreators, val)
		role := strings.ToLower(strings.TrimSpace(creator.Role))
		if role == "" && creator.ID != "" {
			role = refinedRoles[creator.ID]
		}
		if role == "" || role == "aut" || role == "author" {
			primaryAuthors = append(primaryAuthors, val)
		}
	}
	if len(primaryAuthors) > 0 {
		metadata.Authors = primaryAuthors
	} else {
		metadata.Authors = allCreators
	}

	if len(pkg.Metadata.Publisher) > 0 {
		metadata.Publisher = strings.TrimSpace(pkg.Metadata.Publisher[0].Value)
	}

	if len(pkg.Metadata.Description) > 0 {
		metadata.Description = strings.TrimSpace(pkg.Metadata.Description[0].Value)
	}

	if len(pkg.Metadata.Date) > 0 {
		metadata.PubDate = strings.TrimSpace(pkg.Metadata.Date[0].Value)
	}

	if len(pkg.Metadata.Language) > 0 {
		metadata.Language = strings.TrimSpace(pkg.Metadata.Language[0].Value)
	}

	// Extract subjects as tags/genres
	seenGenres := map[string]bool{}
	for _, subj := range pkg.Metadata.Subject {
		val := strings.TrimSpace(subj.Value)
		if val == "" {
			continue
		}
		key := strings.ToLower(val)
		if !seenGenres[key] {
			seenGenres[key] = true
			metadata.Genres = append(metadata.Genres, val)
		}
	}

	// Extract Calibre and EPUB 3 series metadata
	for _, meta := range pkg.Metadata.CoverImage {
		name := strings.ToLower(strings.TrimSpace(meta.Name))
		prop := strings.ToLower(strings.TrimSpace(meta.Property))
		switch {
		case name == "calibre:series" && metadata.Series == "":
			metadata.Series = strings.TrimSpace(meta.Content)
		case name == "calibre:series_index" && metadata.SeriesNumber == 0:
			if num, disp, err := seriesnum.Parse(meta.Content); err == nil {
				metadata.SeriesNumber = num
				metadata.SeriesNumberDisplay = disp
			}
		case prop == "belongs-to-collection" && metadata.Series == "":
			metadata.Series = strings.TrimSpace(meta.Value)
		case prop == "group-position" && metadata.SeriesNumber == 0:
			if num, disp, err := seriesnum.Parse(meta.Value); err == nil {
				metadata.SeriesNumber = num
				metadata.SeriesNumberDisplay = disp
			}
		}
	}

	// Extract ISBN/ASIN from identifiers
	for _, id := range pkg.Metadata.ISBN {
		value := strings.TrimSpace(id.Value)
		scheme := strings.ToLower(strings.TrimSpace(id.Scheme + " " + id.ID))
		if metadata.ISBN == "" {
			if isbn := extractISBNFromIdentifier(value, scheme); isbn != "" {
				metadata.ISBN = isbn
			}
		}
		if metadata.ASIN == "" && (strings.Contains(scheme, "asin") || looksLikeASIN(value)) {
			metadata.ASIN = normalizeASIN(value)
		}
	}

	// Find cover image: EPUB 3 properties="cover-image" first, then EPUB 2 <meta name="cover">
	for _, item := range pkg.Manifest.Items {
		for _, prop := range strings.Fields(strings.ToLower(item.Properties)) {
			if prop == "cover-image" {
				coverPath := resolveEPUBManifestPath(opfDir, item.Href)
				if data := readValidZipEntry(reader, coverPath); data != nil {
					metadata.CoverData = data
				}
				break
			}
		}
		if metadata.CoverData != nil {
			break
		}
	}

	if metadata.CoverData == nil {
		for _, meta := range pkg.Metadata.CoverImage {
			if strings.EqualFold(meta.Name, "cover") && strings.TrimSpace(meta.Content) != "" {
				coverRef := strings.TrimSpace(meta.Content)
				for _, item := range pkg.Manifest.Items {
					if item.ID == coverRef || item.Href == coverRef {
						coverPath := resolveEPUBManifestPath(opfDir, item.Href)
						if data := readValidZipEntry(reader, coverPath); data != nil {
							metadata.CoverData = data
							break
						}
					}
				}
				if metadata.CoverData != nil {
					break
				}
			}
		}
	}

	// If no cover found via meta/properties, look for cover in manifest by convention
	if metadata.CoverData == nil {
		for _, item := range pkg.Manifest.Items {
			if isImageFile(item.Href) && (strings.Contains(strings.ToLower(item.ID), "cover") ||
				strings.Contains(strings.ToLower(item.Href), "cover")) {
				coverPath := resolveEPUBManifestPath(opfDir, item.Href)
				if data := readValidZipEntry(reader, coverPath); data != nil {
					metadata.CoverData = data
					break
				}
			}
		}
	}

	if metadata.CoverData == nil {
		metadata.CoverData = findFolderCoverImage(filePath)
	}

	// Fallback to filename if no title
	if metadata.Title == "" {
		metadata.Title = extractTitleFromFilename(filePath)
	}

	return metadata, nil
}

func normalizeASIN(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	var builder strings.Builder
	for _, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func looksLikeASIN(value string) bool {
	value = normalizeASIN(value)
	if len(value) != 10 {
		return false
	}
	if looksLikeISBN10(value) {
		return false
	}
	hasLetter := false
	for _, r := range value {
		if r >= 'A' && r <= 'Z' {
			hasLetter = true
			break
		}
	}
	return hasLetter
}

func looksLikeISBN10(value string) bool {
	if len(value) != 10 {
		return false
	}
	for i, r := range value {
		if i == 9 && r == 'X' {
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func readZipEntry(reader *zip.ReadCloser, path string) []byte {
	for _, f := range reader.File {
		if f.Name == path {
			rc, err := f.Open()
			if err != nil {
				return nil
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil
			}
			return data
		}
	}
	return nil
}

func readValidZipEntry(reader *zip.ReadCloser, path string) []byte {
	data := readZipEntry(reader, path)
	if isRenderableCoverData(data) {
		return data
	}
	return nil
}

const (
	maxCoverExtractBytes = 32 << 20
	maxCoverImagePixels  = 100_000_000
	maxCoverImageDim     = 20_000
)

func isRenderableCoverData(data []byte) bool {
	if len(data) == 0 {
		return false
	}

	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		return cfg.Width > 0 && cfg.Height > 0 &&
			cfg.Width <= maxCoverImageDim && cfg.Height <= maxCoverImageDim &&
			int64(cfg.Width)*int64(cfg.Height) <= maxCoverImagePixels
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return true
	}
	return false
}

func extractPDFMetadata(ctx context.Context, filePath string) (*BookMetadata, error) {
	metadata := &BookMetadata{
		Authors: []string{},
		Genres:  []string{},
		Source:  "pdf",
	}

	// Try to open PDF and extract basic info
	f, err := os.Open(filePath)
	if err != nil {
		return extractFromFilename(filePath), nil
	}
	defer f.Close()

	// Read first few KB to check for PDF header
	buf := make([]byte, 1024)
	n, _ := f.Read(buf)
	if n < 5 || string(buf[:5]) != "%PDF-" {
		return extractFromFilename(filePath), nil
	}

	if !extractPDFMediaToolMetadata(ctx, filePath, metadata) {
		extractPDFInfoMetadata(filePath, metadata)
		extractPDFXMPMetadata(filePath, metadata)
	}

	filenameMetadata := extractFromFilename(filePath)
	if strings.TrimSpace(metadata.Title) == "" {
		metadata.Title = filenameMetadata.Title
	}
	if len(metadata.Authors) == 0 {
		metadata.Authors = filenameMetadata.Authors
	}
	if metadata.Series == "" {
		metadata.Series = filenameMetadata.Series
	}
	if metadata.SeriesNumber == 0 {
		metadata.SeriesNumber = filenameMetadata.SeriesNumber
		metadata.SeriesNumberDisplay = filenameMetadata.SeriesNumberDisplay
	}

	metadata.CoverData = renderPDFCoverWithContext(ctx, filePath)
	if !isRenderableCoverData(metadata.CoverData) {
		metadata.CoverData = findFolderCoverImage(filePath)
	}

	return metadata, nil
}

func extractPDFMediaToolMetadata(ctx context.Context, filePath string, metadata *BookMetadata) bool {
	res, err := mediatool.PdfMeta(ctx, filePath)
	if err != nil || res == nil {
		return false
	}
	if strings.TrimSpace(res.Title) != "" {
		metadata.Title = strings.TrimSpace(res.Title)
	}
	if len(res.Authors) > 0 {
		authors := []string{}
		for _, a := range res.Authors {
			authors = append(authors, splitAuthors(a)...)
		}
		metadata.Authors = cleanStringList(authors)
	}
	if strings.TrimSpace(res.Publisher) != "" {
		metadata.Publisher = strings.TrimSpace(res.Publisher)
	}
	if desc := firstNonEmpty(res.Description, res.Subject); desc != "" {
		metadata.Description = desc
	}
	if strings.TrimSpace(res.PubDate) != "" {
		metadata.PubDate = normalizeISODate(res.PubDate)
	}
	if strings.TrimSpace(res.Language) != "" {
		metadata.Language = strings.TrimSpace(res.Language)
	}
	if res.PageCount > 0 {
		metadata.PageCount = res.PageCount
	}
	return res.PageCount > 0 || metadata.Title != "" || len(metadata.Authors) > 0
}

func extractPDFInfoMetadata(filePath string, metadata *BookMetadata) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdfinfo", "-enc", "UTF-8", filePath)
	output, err := cmd.Output()
	if err != nil {
		return
	}

	for _, line := range strings.Split(string(output), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}

		switch key {
		case "Title":
			metadata.Title = value
		case "Author":
			metadata.Authors = splitAuthors(value)
		case "Subject":
			metadata.Description = value
		case "Pages":
			if pages, err := strconv.Atoi(value); err == nil && pages > 0 {
				metadata.PageCount = pages
			}
		case "CreationDate":
			if metadata.PubDate == "" {
				metadata.PubDate = normalizePDFInfoDate(value)
			}
		}
	}
}

func extractPDFXMPMetadata(filePath string, metadata *BookMetadata) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdfinfo", "-meta", filePath)
	output, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(output)) == 0 {
		return
	}

	decoder := xml.NewDecoder(bytes.NewReader(output))
	stack := []xml.Name{}
	var xmpAuthors []string
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}

		switch t := token.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			text := strings.TrimSpace(string(t))
			if text == "" || len(stack) == 0 {
				continue
			}
			leaf := stack[len(stack)-1].Local
			parent := ""
			grandparent := ""
			if len(stack) >= 2 {
				parent = stack[len(stack)-2].Local
			}
			if len(stack) >= 3 {
				grandparent = stack[len(stack)-3].Local
			}

			switch {
			case leaf == "li" && parent == "Alt" && grandparent == "title":
				metadata.Title = text
			case leaf == "li" && parent == "Seq" && grandparent == "creator":
				xmpAuthors = append(xmpAuthors, splitAuthors(text)...)
			case leaf == "li" && parent == "Bag" && grandparent == "publisher" && metadata.Publisher == "":
				metadata.Publisher = text
			case leaf == "li" && parent == "Alt" && grandparent == "description" && metadata.Description == "":
				metadata.Description = text
			case leaf == "CreateDate" && metadata.PubDate == "":
				metadata.PubDate = normalizeISODate(text)
			case leaf == "MetadataDate" && metadata.PubDate == "":
				metadata.PubDate = normalizeISODate(text)
			case leaf == "Language" && metadata.Language == "":
				metadata.Language = text
			}
		}
	}
	if len(xmpAuthors) > 0 {
		metadata.Authors = cleanStringList(xmpAuthors)
	}
}

func isAuthorSuffixToken(s string) bool {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(s), ".")) {
	case "jr", "sr", "ii", "iii", "iv", "v", "phd", "md", "esq", "dds", "jd", "edd":
		return true
	default:
		return false
	}
}

func splitAuthors(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}

	separators := []string{";", " & ", " and "}
	for _, separator := range separators {
		if strings.Contains(value, separator) {
			return cleanStringList(strings.Split(value, separator))
		}
	}

	// Preserve single "Last, First" or "Name, Jr." forms rather than splitting one person in two.
	if strings.Count(value, ",") == 1 {
		left, right, _ := strings.Cut(value, ",")
		leftFields := strings.Fields(strings.TrimSpace(left))
		rightTrimmed := strings.TrimSpace(right)
		if len(leftFields) == 1 || isAuthorSuffixToken(rightTrimmed) {
			return []string{value}
		}
	}
	return cleanStringList(strings.Split(value, ","))
}

func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if strings.Contains(value, ";") {
		return cleanStringList(strings.Split(value, ";"))
	}
	return cleanStringList(strings.Split(value, ","))
}

func firstListValue(value string) string {
	values := splitList(value)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func cleanStringList(values []string) []string {
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func normalizeISODate(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if len(value) >= 10 && value[4] == '-' && value[7] == '-' {
		return value[:10]
	}
	if len(value) >= 4 && isDigits(value[:4]) {
		return value[:4]
	}
	return value
}

func normalizePDFInfoDate(value string) string {
	parts := strings.Fields(value)
	if len(parts) >= 5 {
		month := map[string]string{
			"Jan": "01", "Feb": "02", "Mar": "03", "Apr": "04",
			"May": "05", "Jun": "06", "Jul": "07", "Aug": "08",
			"Sep": "09", "Oct": "10", "Nov": "11", "Dec": "12",
		}[parts[1]]
		if month != "" && isDigits(parts[2]) && isDigits(parts[4]) {
			day, _ := strconv.Atoi(parts[2])
			return fmt.Sprintf("%s-%s-%02d", parts[4], month, day)
		}
	}
	if strings.HasPrefix(value, "D:") && len(value) >= 10 && isDigits(value[2:10]) {
		return fmt.Sprintf("%s-%s-%s", value[2:6], value[6:8], value[8:10])
	}
	return normalizeISODate(value)
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CBX (comic book archive) metadata extraction
type comicInfoXML struct {
	XMLName   xml.Name           `xml:"ComicInfo"`
	Title     string             `xml:"Title"`
	Series    string             `xml:"Series"`
	Summary   string             `xml:"Summary"`
	Writer    string             `xml:"Writer"`
	Publisher string             `xml:"Publisher"`
	Genre     string             `xml:"Genre"`
	Year      int                `xml:"Year"`
	Month     int                `xml:"Month"`
	Number    string             `xml:"Number"`
	Pages     []comicInfoPageXML `xml:"Pages>Page"`
}

type comicInfoPageXML struct {
	Image int    `xml:"Image,attr"`
	Type  string `xml:"Type,attr"`
}

type comicArchiveEntry struct {
	Name string
}

type comicArchiveCommand struct {
	name        string
	listArgs    func(filePath string) []string
	extractArgs func(filePath string, entryName string) []string
}

func extractCBXMetadata(ctx context.Context, filePath string, options ExtractOptions) (*BookMetadata, error) {
	metadata := extractFromFilename(filePath)
	metadata.Source = "cbx"
	if metadata.Authors == nil {
		metadata.Authors = []string{}
	}
	if metadata.Genres == nil {
		metadata.Genres = []string{}
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	archiveKind := ext
	switch comicarchive.SniffFormat(filePath) {
	case "zip":
		archiveKind = ".cbz"
	case "rar":
		archiveKind = ".cbr"
	case "7z":
		archiveKind = ".cb7"
	case "tar":
		archiveKind = ".cbt"
	}

	switch archiveKind {
	case ".cbz":
		// ZIP archive
		reader, err := zip.OpenReader(filePath)
		if err != nil {
			return extractFromFilename(filePath), nil
		}
		defer reader.Close()

		imageFiles := zipImageFiles(reader)
		metadata.PageCount = len(imageFiles)

		// Look for ComicInfo.xml
		var comicInfo comicInfoXML
		for _, f := range reader.File {
			if strings.EqualFold(archiveEntryBaseName(f.Name), "ComicInfo.xml") {
				rc, err := f.Open()
				if err != nil {
					break
				}
				data, err := io.ReadAll(rc)
				rc.Close()
				if err != nil {
					break
				}

				if err := xml.Unmarshal(data, &comicInfo); err == nil {
					applyComicInfoMetadata(metadata, comicInfo)
				}
				break
			}
		}

		metadata.CoverData = extractBestZipComicCover(imageFiles, comicInfo, options)

	case ".cbt", ".cb7":
		if listed, listErr := mediatool.ArchiveList(ctx, filePath); listErr == nil && listed != nil && listed.PageCount > 0 {
			metadata.PageCount = listed.PageCount
			entries := make([]comicArchiveEntry, 0, len(listed.Entries))
			for _, name := range listed.Entries {
				entries = append(entries, comicArchiveEntry{Name: name})
			}
			imageEntries := comicImageEntries(entries)
			var comicInfo comicInfoXML
			for _, entry := range entries {
				if strings.EqualFold(archiveEntryBaseName(entry.Name), "ComicInfo.xml") {
					if data, extractErr := extractArchiveEntryWithMediaTool(ctx, filePath, entry.Name); extractErr == nil {
						_ = xml.Unmarshal(data, &comicInfo)
					}
					break
				}
			}
			applyComicInfoMetadata(metadata, comicInfo)
			candidates := selectExternalComicCoverCandidates(imageEntries, comicInfo)
			if len(candidates) > 5 {
				candidates = candidates[:5]
			}
			for _, candidate := range candidates {
				if data, extractErr := extractArchiveEntryWithMediaTool(ctx, filePath, candidate.entry.Name); extractErr == nil && isRenderableCoverData(data) {
					if candidate.firstPageFallback {
						metadata.CoverData = cropComicSpreadFallbackCover(data, options.ComicSpreadFallbackSide)
					} else {
						metadata.CoverData = data
					}
					break
				}
			}
			break
		}
		entries, command, err := listExternalComicArchive(filePath, archiveKind)
		if err == nil {
			imageEntries := comicImageEntries(entries)
			metadata.PageCount = len(imageEntries)
			comicInfo := extractExternalComicInfo(filePath, archiveKind, command, entries)
			applyComicInfoMetadata(metadata, comicInfo)
			metadata.CoverData = extractBestExternalComicCover(filePath, archiveKind, command, imageEntries, comicInfo, options)
		}

	case ".cbr":
		if extractNativeRARComicMetadata(filePath, metadata, options) {
			break
		}
		entries, command, err := listExternalComicArchive(filePath, archiveKind)
		if err == nil {
			imageEntries := comicImageEntries(entries)
			metadata.PageCount = len(imageEntries)
			comicInfo := extractExternalComicInfo(filePath, archiveKind, command, entries)
			applyComicInfoMetadata(metadata, comicInfo)
			metadata.CoverData = extractBestExternalComicCover(filePath, archiveKind, command, imageEntries, comicInfo, options)
		}
	}

	if !isRenderableCoverData(metadata.CoverData) {
		metadata.CoverData = findFolderCoverImage(filePath)
	}

	if metadata.Title == "" {
		metadata.Title = extractTitleFromFilename(filePath)
	}

	return metadata, nil
}

func isImageFile(filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp" || ext == ".gif"
}

func zipImageFiles(reader *zip.ReadCloser) []*zip.File {
	files := make([]*zip.File, 0, len(reader.File))
	for _, f := range reader.File {
		if !f.FileInfo().IsDir() && isImageFile(f.Name) && !isIgnoredArchiveEntryName(f.Name) {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return naturalCompareArchiveNames(files[i].Name, files[j].Name) < 0
	})
	return files
}

func applyComicInfoMetadata(metadata *BookMetadata, comicInfo comicInfoXML) {
	if comicInfo.Title != "" {
		metadata.Title = strings.TrimSpace(comicInfo.Title)
	}
	if comicInfo.Series != "" {
		metadata.Series = strings.TrimSpace(comicInfo.Series)
	}
	if comicInfo.Summary != "" {
		metadata.Description = strings.TrimSpace(comicInfo.Summary)
	}
	if comicInfo.Writer != "" {
		metadata.Authors = cleanStringList(strings.Split(comicInfo.Writer, ","))
	}
	if comicInfo.Publisher != "" {
		metadata.Publisher = strings.TrimSpace(comicInfo.Publisher)
	}
	if comicInfo.Genre != "" {
		metadata.Genres = cleanStringList(strings.Split(comicInfo.Genre, ","))
	}
	if comicInfo.Year > 0 && metadata.PubDate == "" {
		if comicInfo.Month >= 1 && comicInfo.Month <= 12 {
			metadata.PubDate = fmt.Sprintf("%04d-%02d", comicInfo.Year, comicInfo.Month)
		} else {
			metadata.PubDate = strconv.Itoa(comicInfo.Year)
		}
	}
	if comicInfo.Number != "" {
		if number, display, err := seriesnum.Parse(comicInfo.Number); err == nil {
			metadata.SeriesNumber = number
			metadata.SeriesNumberDisplay = display
		}
	}
}

type zipComicCoverCandidate struct {
	file              *zip.File
	firstPageFallback bool
}

type externalComicCoverCandidate struct {
	entry             comicArchiveEntry
	firstPageFallback bool
}

func extractBestZipComicCover(files []*zip.File, comicInfo comicInfoXML, options ExtractOptions) []byte {
	for _, candidate := range selectZipComicCoverCandidates(files, comicInfo) {
		rc, err := candidate.file.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxCoverExtractBytes+1))
		rc.Close()
		if err != nil || len(data) > maxCoverExtractBytes {
			continue
		}
		if isRenderableCoverData(data) {
			if candidate.firstPageFallback {
				return cropComicSpreadFallbackCover(data, options.ComicSpreadFallbackSide)
			}
			return data
		}
	}
	return nil
}

func selectZipComicCoverCandidates(files []*zip.File, comicInfo comicInfoXML) []zipComicCoverCandidate {
	candidates := []zipComicCoverCandidate{}
	seen := map[*zip.File]bool{}

	add := func(f *zip.File, firstPageFallback bool) {
		if f != nil && !seen[f] {
			seen[f] = true
			candidates = append(candidates, zipComicCoverCandidate{
				file:              f,
				firstPageFallback: firstPageFallback,
			})
		}
	}

	for _, page := range comicInfo.Pages {
		if isComicCoverPageType(page.Type) && page.Image >= 0 && page.Image < len(files) {
			add(files[page.Image], false)
		}
	}

	for _, f := range namedZipComicCoverCandidates(files) {
		add(f, false)
	}

	for index, f := range files {
		add(f, index == 0)
	}

	return candidates
}

func namedZipComicCoverCandidates(files []*zip.File) []*zip.File {
	type candidate struct {
		file     *zip.File
		priority int
	}

	candidates := []candidate{}
	for _, f := range files {
		if priority := archiveCoverNamePriority(f.Name); priority < 100 {
			candidates = append(candidates, candidate{file: f, priority: priority})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority < candidates[j].priority
		}
		return naturalCompareArchiveNames(candidates[i].file.Name, candidates[j].file.Name) < 0
	})

	out := make([]*zip.File, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.file)
	}
	return out
}

func listExternalComicArchive(filePath, ext string) ([]comicArchiveEntry, comicArchiveCommand, error) {
	commands := externalComicArchiveCommands(ext)
	var lastErr error

	for _, command := range commands {
		if _, err := exec.LookPath(command.name); err != nil {
			lastErr = err
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		output, err := exec.CommandContext(ctx, command.name, command.listArgs(filePath)...).CombinedOutput()
		cancel()
		if err != nil {
			lastErr = fmt.Errorf("%s failed to list comic archive: %w: %s", command.name, err, strings.TrimSpace(string(output)))
			continue
		}

		entries := parseExternalComicArchiveList(command.name, string(output))
		if len(comicImageEntries(entries)) == 0 {
			lastErr = fmt.Errorf("%s found no image pages in comic archive", command.name)
			continue
		}

		return entries, command, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no supported comic extraction tool found")
	}
	return nil, comicArchiveCommand{}, lastErr
}

func extractNativeRARComicMetadata(filePath string, metadata *BookMetadata, options ExtractOptions) bool {
	rarEntries, err := comicarchive.ListRAR(filePath)
	if err != nil || len(rarEntries) == 0 {
		return false
	}

	entries := make([]comicArchiveEntry, 0, len(rarEntries))
	comicInfoEntry := ""
	for _, entry := range rarEntries {
		if entry.Name == "" || isIgnoredArchiveEntryName(entry.Name) {
			continue
		}
		if isImageFile(entry.Name) {
			entries = append(entries, comicArchiveEntry{Name: entry.Name})
		} else if comicInfoEntry == "" && strings.EqualFold(archiveEntryBaseName(entry.Name), "ComicInfo.xml") {
			comicInfoEntry = entry.Name
		}
	}

	imageEntries := comicImageEntries(entries)
	if len(imageEntries) == 0 {
		return false
	}
	metadata.PageCount = len(imageEntries)

	var comicInfo comicInfoXML
	if comicInfoEntry != "" {
		if data, readErr := comicarchive.ReadRAREntry(filePath, comicInfoEntry, 2<<20); readErr == nil {
			if xml.Unmarshal(data, &comicInfo) == nil {
				applyComicInfoMetadata(metadata, comicInfo)
			}
		}
	}

	candidates := selectExternalComicCoverCandidates(imageEntries, comicInfo)
	const maxCandidatesToProbe = 5
	if len(candidates) > maxCandidatesToProbe {
		candidates = candidates[:maxCandidatesToProbe]
	}

	wantNames := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		wantNames = append(wantNames, candidate.entry.Name)
	}
	extracted, _ := comicarchive.ReadRAREntries(filePath, wantNames, maxCoverExtractBytes)
	for _, candidate := range candidates {
		data, ok := extracted[candidate.entry.Name]
		if !ok || !isRenderableCoverData(data) {
			continue
		}
		if candidate.firstPageFallback {
			metadata.CoverData = cropComicSpreadFallbackCover(data, options.ComicSpreadFallbackSide)
		} else {
			metadata.CoverData = data
		}
		break
	}

	return true
}

func externalComicArchiveCommands(ext string) []comicArchiveCommand {
	unrarCmd := comicArchiveCommand{
		name: "unrar",
		listArgs: func(filePath string) []string {
			return []string{"lb", "-c-", "--", filePath}
		},
		extractArgs: func(filePath string, entryName string) []string {
			return []string{"p", "-inul", "-c-", "--", filePath, entryName}
		},
	}
	sevenZipCmd := comicArchiveCommand{
		name: "7z",
		listArgs: func(filePath string) []string {
			return []string{"l", "-slt", "--", filePath}
		},
		extractArgs: func(filePath string, entryName string) []string {
			return []string{"x", "-so", "-bd", "-y", "--", filePath, entryName}
		},
	}
	bsdtarCmd := comicArchiveCommand{
		name: "bsdtar",
		listArgs: func(filePath string) []string {
			return []string{"-tf", filePath}
		},
		extractArgs: func(filePath string, entryName string) []string {
			return []string{"-xOf", filePath, "--", entryName}
		},
	}

	if ext == ".cbr" {
		return []comicArchiveCommand{unrarCmd, bsdtarCmd, sevenZipCmd}
	}
	return []comicArchiveCommand{sevenZipCmd, bsdtarCmd}
}

func parseExternalComicArchiveList(toolName, output string) []comicArchiveEntry {
	names := []string{}
	if toolName == "7z" {
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Path = ") {
				names = append(names, strings.TrimSpace(strings.TrimPrefix(line, "Path = ")))
			}
		}
	} else {
		for _, line := range strings.Split(output, "\n") {
			names = append(names, strings.TrimSpace(line))
		}
	}

	entries := make([]comicArchiveEntry, 0, len(names))
	for _, name := range names {
		if name == "" || name == "." || strings.HasSuffix(name, "/") || strings.HasSuffix(name, "\\") || isIgnoredArchiveEntryName(name) {
			continue
		}
		if isImageFile(name) {
			entries = append(entries, comicArchiveEntry{Name: name})
			continue
		}
		if strings.EqualFold(archiveEntryBaseName(name), "ComicInfo.xml") {
			entries = append(entries, comicArchiveEntry{Name: name})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return naturalCompareArchiveNames(entries[i].Name, entries[j].Name) < 0
	})

	return entries
}

func comicImageEntries(entries []comicArchiveEntry) []comicArchiveEntry {
	images := make([]comicArchiveEntry, 0, len(entries))
	for _, entry := range entries {
		if isImageFile(entry.Name) {
			images = append(images, entry)
		}
	}
	sort.Slice(images, func(i, j int) bool {
		return naturalCompareArchiveNames(images[i].Name, images[j].Name) < 0
	})
	return images
}

func extractExternalComicInfo(filePath, ext string, preferredCommand comicArchiveCommand, entries []comicArchiveEntry) comicInfoXML {
	for _, entry := range entries {
		if !strings.EqualFold(archiveEntryBaseName(entry.Name), "ComicInfo.xml") {
			continue
		}
		for _, command := range orderedExternalComicArchiveCommands(ext, preferredCommand) {
			if _, err := exec.LookPath(command.name); err != nil {
				continue
			}
			data, err := extractExternalComicArchiveEntry(filePath, command, entry.Name)
			if err != nil {
				continue
			}
			var comicInfo comicInfoXML
			if err := xml.Unmarshal(data, &comicInfo); err == nil {
				return comicInfo
			}
		}
	}
	return comicInfoXML{}
}

func extractBestExternalComicCover(filePath, ext string, preferredCommand comicArchiveCommand, imageEntries []comicArchiveEntry, comicInfo comicInfoXML, options ExtractOptions) []byte {
	commands := orderedExternalComicArchiveCommands(ext, preferredCommand)
	candidates := selectExternalComicCoverCandidates(imageEntries, comicInfo)
	const maxCandidatesToProbe = 5
	if len(candidates) > maxCandidatesToProbe {
		candidates = candidates[:maxCandidatesToProbe]
	}
	deadline := time.Now().Add(90 * time.Second)
	for _, candidate := range candidates {
		if time.Now().After(deadline) {
			break
		}
		for _, command := range commands {
			if time.Now().After(deadline) {
				break
			}
			if _, err := exec.LookPath(command.name); err != nil {
				continue
			}
			data, err := extractExternalComicArchiveEntry(filePath, command, candidate.entry.Name)
			if err == nil && isRenderableCoverData(data) {
				if candidate.firstPageFallback {
					return cropComicSpreadFallbackCover(data, options.ComicSpreadFallbackSide)
				}
				return data
			}
		}
	}
	return nil
}

func orderedExternalComicArchiveCommands(ext string, preferred comicArchiveCommand) []comicArchiveCommand {
	commands := []comicArchiveCommand{}
	if preferred.name != "" {
		commands = append(commands, preferred)
	}
	for _, command := range externalComicArchiveCommands(ext) {
		if command.name != preferred.name {
			commands = append(commands, command)
		}
	}
	return commands
}

func extractExternalComicArchiveEntry(filePath string, command comicArchiveCommand, entryName string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, command.name, command.extractArgs(filePath, entryName)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s failed to extract %s: %w: %s", command.name, entryName, err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

func selectExternalComicCoverCandidates(entries []comicArchiveEntry, comicInfo comicInfoXML) []externalComicCoverCandidate {
	candidates := []externalComicCoverCandidate{}
	seen := map[string]bool{}

	add := func(entry comicArchiveEntry, firstPageFallback bool) {
		key := strings.ToLower(entry.Name)
		if entry.Name != "" && !seen[key] {
			seen[key] = true
			candidates = append(candidates, externalComicCoverCandidate{
				entry:             entry,
				firstPageFallback: firstPageFallback,
			})
		}
	}

	for _, page := range comicInfo.Pages {
		if isComicCoverPageType(page.Type) && page.Image >= 0 && page.Image < len(entries) {
			add(entries[page.Image], false)
		}
	}

	for _, entry := range namedExternalComicCoverCandidates(entries) {
		add(entry, false)
	}

	for index, entry := range entries {
		add(entry, index == 0)
	}

	return candidates
}

func namedExternalComicCoverCandidates(entries []comicArchiveEntry) []comicArchiveEntry {
	type candidate struct {
		entry    comicArchiveEntry
		priority int
	}

	candidates := []candidate{}
	for _, entry := range entries {
		if priority := archiveCoverNamePriority(entry.Name); priority < 100 {
			candidates = append(candidates, candidate{entry: entry, priority: priority})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority < candidates[j].priority
		}
		return naturalCompareArchiveNames(candidates[i].entry.Name, candidates[j].entry.Name) < 0
	})

	out := make([]comicArchiveEntry, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.entry)
	}
	return out
}

func isComicCoverPageType(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	return normalized == "frontcover" || normalized == "front cover" || normalized == "cover"
}

func cropComicSpreadFallbackCover(data []byte, side string) []byte {
	if strings.TrimSpace(side) == "" {
		return data
	}
	side = coverprefs.NormalizeComicSpreadFallback(side, false)
	if side == coverprefs.ComicSpreadFallbackDisabled {
		return data
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxCoverImageDim || cfg.Height > maxCoverImageDim ||
		int64(cfg.Width)*int64(cfg.Height) > maxCoverImagePixels {
		return data
	}
	if float64(cfg.Width)/float64(cfg.Height) < comicSpreadFallbackAspectThreshold {
		return data
	}

	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}

	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if width < 2 || height < 1 {
		return data
	}

	halfWidth := width / 2
	rect := image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Min.X+halfWidth, bounds.Max.Y)
	if side == coverprefs.ComicSpreadFallbackRight {
		rect = image.Rect(bounds.Max.X-halfWidth, bounds.Min.Y, bounds.Max.X, bounds.Max.Y)
	}

	cropped := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(cropped, cropped.Bounds(), img, rect.Min, draw.Src)

	var out bytes.Buffer
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		err = jpeg.Encode(&out, cropped, &jpeg.Options{Quality: 92})
	case "png":
		err = png.Encode(&out, cropped)
	case "gif":
		err = gif.Encode(&out, cropped, nil)
	default:
		return data
	}
	if err != nil || out.Len() == 0 {
		return data
	}
	return out.Bytes()
}

func archiveCoverNamePriority(name string) int {
	base := strings.ToLower(strings.TrimSuffix(archiveEntryBaseName(name), filepath.Ext(name)))
	switch base {
	case "cover":
		return 0
	case "front", "frontcover", "front_cover", "folder", "poster":
		return 5
	case "thumbnail", "thumb":
		return 20
	default:
		if strings.Contains(base, "back") || strings.Contains(base, "rear") ||
			strings.Contains(base, "inside") || strings.Contains(base, "inner") ||
			strings.Contains(base, "variant") {
			return 100
		}
		if strings.Contains(base, "frontcover") || strings.Contains(base, "front_cover") || strings.Contains(base, "front-cover") {
			return 10
		}
		if strings.Contains(base, "cover") {
			return 15
		}
		if strings.Contains(base, "front") || strings.Contains(base, "folder") {
			return 25
		}
	}
	return 100
}

func isIgnoredArchiveEntryName(name string) bool {
	normalized := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalized, "__MACOSX/") || strings.Contains(normalized, "/__MACOSX/") {
		return true
	}
	for _, part := range strings.Split(normalized, "/") {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func archiveEntryBaseName(name string) string {
	return path.Base(strings.ReplaceAll(name, "\\", "/"))
}

func naturalCompareArchiveNames(a, b string) int {
	a = strings.ToLower(strings.ReplaceAll(a, "\\", "/"))
	b = strings.ToLower(strings.ReplaceAll(b, "\\", "/"))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		aDigit := a[i] >= '0' && a[i] <= '9'
		bDigit := b[j] >= '0' && b[j] <= '9'
		if aDigit && bDigit {
			iStart, jStart := i, j
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			aNum := strings.TrimLeft(a[iStart:i], "0")
			bNum := strings.TrimLeft(b[jStart:j], "0")
			if aNum == "" {
				aNum = "0"
			}
			if bNum == "" {
				bNum = "0"
			}
			if len(aNum) != len(bNum) {
				if len(aNum) < len(bNum) {
					return -1
				}
				return 1
			}
			if aNum != bNum {
				if aNum < bNum {
					return -1
				}
				return 1
			}
			if (i - iStart) != (j - jStart) {
				if (i - iStart) < (j - jStart) {
					return -1
				}
				return 1
			}
			continue
		}

		if a[i] != b[j] {
			if a[i] < b[j] {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	if len(a) == len(b) {
		return 0
	}
	if len(a) < len(b) {
		return -1
	}
	return 1
}

func findFolderCoverImage(filePath string) []byte {
	dir := filepath.Dir(filePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	bookBase := strings.ToLower(strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath)))

	type candidate struct {
		path     string
		priority int
	}

	var candidates []candidate
	for _, entry := range entries {
		if entry.IsDir() || !isImageFile(entry.Name()) {
			continue
		}
		name := strings.ToLower(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		priority := 100
		switch name {
		case "cover", "folder", "front", "poster", "thumbnail":
			priority = 0
		default:
			if name == bookBase {
				priority = 5
			} else if strings.Contains(name, "cover") {
				priority = 10
			} else if strings.Contains(name, "front") || strings.Contains(name, "folder") {
				priority = 20
			} else {
				continue
			}
		}
		candidates = append(candidates, candidate{
			path:     filepath.Join(dir, entry.Name()),
			priority: priority,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority < candidates[j].priority
		}
		return strings.ToLower(candidates[i].path) < strings.ToLower(candidates[j].path)
	})

	for _, candidate := range candidates {
		data, err := os.ReadFile(candidate.path)
		if err == nil && isRenderableCoverData(data) {
			return data
		}
	}

	return nil
}

func renderPDFCover(filePath string) []byte {
	return renderPDFCoverWithContext(context.Background(), filePath)
}

func renderPDFCoverWithContext(ctx context.Context, filePath string) []byte {
	// Fast path: extract dominant embedded page-1 JPEG XObject directly via Blood's cryptorum-media.
	if tempDir, err := os.MkdirTemp("", "cryptorum-pdf-fastcover-*"); err == nil {
		outPath := filepath.Join(tempDir, "cover.jpg")
		if err := mediatool.PdfCover(ctx, filePath, outPath); err == nil {
			if data, readErr := os.ReadFile(outPath); readErr == nil && isRenderableCoverData(data) {
				_ = os.RemoveAll(tempDir)
				return data
			}
		}
		_ = os.RemoveAll(tempDir)
	}

	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return nil
	}

	tempDir, err := os.MkdirTemp("", "cryptorum-pdf-cover-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tempDir)

	prefix := filepath.Join(tempDir, "cover")
	runPDFToPPM := func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "pdftoppm", args...).Run()
	}

	if err := runPDFToPPM("-f", "1", "-singlefile", "-jpeg", "-r", "150", "-cropbox", filePath, prefix); err == nil {
		if data, readErr := os.ReadFile(prefix + ".jpg"); readErr == nil && len(data) > 0 {
			return data
		}
	}

	if err := runPDFToPPM("-f", "1", "-singlefile", "-png", "-r", "150", "-cropbox", filePath, prefix); err == nil {
		if data, readErr := os.ReadFile(prefix + ".png"); readErr == nil && len(data) > 0 {
			return data
		}
	}

	if err := runPDFToPPM("-f", "1", "-singlefile", "-jpeg", "-r", "150", filePath, prefix); err == nil {
		if data, readErr := os.ReadFile(prefix + ".jpg"); readErr == nil && len(data) > 0 {
			return data
		}
	}

	if err := runPDFToPPM("-f", "1", "-singlefile", "-png", "-r", "150", filePath, prefix); err != nil {
		return nil
	}
	data, err := os.ReadFile(prefix + ".png")
	if err != nil {
		return nil
	}
	return data
}

// Audio metadata & embedded cover extraction via cryptorum-media (Blood tool)
func extractAudioMetadata(ctx context.Context, filePath string) (*BookMetadata, error) {
	metadata, coverData := extractAudioWithMediaTool(ctx, filePath)
	if metadata == nil {
		metadata = extractFromFilename(filePath)
	}
	if isRenderableCoverData(coverData) {
		metadata.CoverData = coverData
	}
	if !isRenderableCoverData(metadata.CoverData) {
		metadata.CoverData = findFolderCoverImage(filePath)
	}
	return metadata, nil
}

func extractAudioWithMediaTool(ctx context.Context, filePath string) (*BookMetadata, []byte) {
	tempDir, err := os.MkdirTemp("", "cryptorum-audio-cover-*")
	if err != nil {
		return nil, nil
	}
	defer os.RemoveAll(tempDir)

	coverPath := filepath.Join(tempDir, "cover.bin")
	probed, err := mediatool.AudioProbe(ctx, filePath, coverPath)
	if err != nil || probed == nil {
		return nil, nil
	}

	var coverBytes []byte
	if probed.HasCover {
		if data, readErr := os.ReadFile(coverPath); readErr == nil && isRenderableCoverData(data) {
			coverBytes = data
		}
	}

	authors := []string{}
	for _, artist := range probed.Artists {
		authors = append(authors, splitAuthors(artist)...)
	}
	if len(authors) == 0 && strings.TrimSpace(probed.AlbumArtist) != "" {
		authors = splitAuthors(probed.AlbumArtist)
	}

	metadata := &BookMetadata{
		Title:       firstNonEmpty(probed.Title, probed.Album),
		Authors:     cleanStringList(authors),
		Publisher:   strings.TrimSpace(probed.Publisher),
		PubDate:     normalizeISODate(probed.ReleaseDate),
		Description: strings.TrimSpace(probed.Description),
		Genres:      splitList(probed.Genre),
		ISBN:        strings.TrimSpace(probed.ISBN),
		ASIN:        normalizeASIN(probed.ASIN),
		Language:    firstListValue(probed.Language),
		Source:      "cryptorum-media",
	}

	if metadata.Title == "" && len(metadata.Authors) == 0 && metadata.Publisher == "" && metadata.PubDate == "" {
		return nil, coverBytes
	}

	filenameMetadata := extractFromFilename(filePath)
	if metadata.Title == "" {
		metadata.Title = filenameMetadata.Title
	}
	if len(metadata.Authors) == 0 {
		metadata.Authors = filenameMetadata.Authors
	}
	return metadata, coverBytes
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// Ebook metadata & cover extraction via cryptorum-media (Blood tool)
func extractMediaToolEbookMetadata(ctx context.Context, filePath string) (*BookMetadata, error) {
	metadata, coverData := extractWithMediaTool(ctx, filePath)
	if metadata == nil {
		metadata = extractFromFilename(filePath)
	}
	if isRenderableCoverData(coverData) {
		metadata.CoverData = coverData
	}
	if !isRenderableCoverData(metadata.CoverData) {
		metadata.CoverData = findFolderCoverImage(filePath)
	}
	return metadata, nil
}

func extractArchiveEntryWithMediaTool(ctx context.Context, archivePath, entryName string) ([]byte, error) {
	tempDir, err := os.MkdirTemp("", "cryptorum-archive-entry-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)
	outPath := filepath.Join(tempDir, "entry.bin")
	if err := mediatool.ArchiveExtract(ctx, archivePath, entryName, outPath); err != nil {
		return nil, err
	}
	return os.ReadFile(outPath)
}

func stripCalibreSortBrackets(value string) string {
	var out strings.Builder
	depth := 0
	for _, r := range value {
		if r == '[' {
			depth++
			continue
		}
		if r == ']' {
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 {
			out.WriteRune(r)
		}
	}
	return strings.TrimSpace(out.String())
}

func extractWithMediaTool(ctx context.Context, filePath string) (*BookMetadata, []byte) {
	tempDir, err := os.MkdirTemp("", "cryptorum-ebook-cover-*")
	if err != nil {
		return nil, nil
	}
	defer os.RemoveAll(tempDir)

	coverPath := filepath.Join(tempDir, "cover.bin")
	res, err := mediatool.EbookMeta(ctx, filePath, coverPath)
	if err != nil || res == nil {
		return nil, nil
	}

	var coverBytes []byte
	if res.HasCover {
		if data, readErr := os.ReadFile(coverPath); readErr == nil && isRenderableCoverData(data) {
			coverBytes = data
		}
	}

	authors := []string{}
	for _, author := range res.Authors {
		authors = append(authors, splitAuthors(stripCalibreSortBrackets(author))...)
	}

	metadata := &BookMetadata{
		Title:       strings.TrimSpace(res.Title),
		Authors:     cleanStringList(authors),
		Publisher:   strings.TrimSpace(res.Publisher),
		PubDate:     normalizeISODate(res.PubDate),
		Description: strings.TrimSpace(res.Description),
		Genres:      cleanStringList(res.Tags),
		ISBN:        strings.TrimSpace(res.ISBN),
		ASIN:        normalizeASIN(res.ASIN),
		Language:    firstListValue(res.Language),
		Series:      strings.TrimSpace(res.Series),
		Source:      "cryptorum-media",
	}
	if strings.TrimSpace(res.SeriesIndex) != "" {
		if number, display, parseErr := seriesnum.Parse(res.SeriesIndex); parseErr == nil {
			metadata.SeriesNumber = number
			metadata.SeriesNumberDisplay = display
		}
	}

	if metadata.Title == "" && len(metadata.Authors) == 0 && metadata.Publisher == "" && metadata.ISBN == "" && metadata.ASIN == "" {
		return nil, coverBytes
	}

	filenameMetadata := extractFromFilename(filePath)
	if metadata.Title == "" {
		metadata.Title = filenameMetadata.Title
	}
	if len(metadata.Authors) == 0 {
		metadata.Authors = filenameMetadata.Authors
	}
	return metadata, coverBytes
}

// extractFromFilename extracts metadata from filename patterns.
// Default dash convention is "Title - Author".
func extractFromFilename(filePath string) *BookMetadata {
	result := parseFilenameMetadata(filePath, true)
	// Preserve the established series parser, then use the more conservative
	// shared parser for ordinary title/author filenames.
	if result.Series != "" {
		return result
	}
	analysis := filenameinfo.Analyze(filePath)
	result.Title = analysis.Title
	result.Authors = append([]string{}, analysis.Authors...)
	return result
}

// extractFromFilenameAuthorFirst is the historical "Author - Title" parser.
// It exists so repairs can detect books that were imported under that convention.
func extractFromFilenameAuthorFirst(filePath string) *BookMetadata {
	return parseFilenameMetadata(filePath, false)
}

func parseFilenameMetadata(filePath string, titleFirst bool) *BookMetadata {
	metadata := &BookMetadata{
		Authors: []string{},
		Genres:  []string{},
		Source:  "filename",
	}

	filename := filepath.Base(filePath)
	name := strings.TrimSuffix(filename, filepath.Ext(filename))
	if titleFirst {
		parseTitleFirstFilename(name, metadata)
	} else {
		parseAuthorFirstFilename(name, metadata)
	}
	return metadata
}

func parseTitleFirstFilename(name string, metadata *BookMetadata) {
	// Pattern: "Series 01 - Title" or "Series IV - Title"
	if series, number, display, title, ok := parseSeriesTitlePattern(name); ok {
		metadata.Series = series
		metadata.SeriesNumber = number
		metadata.SeriesNumberDisplay = display
		metadata.Title = title
		return
	}

	parts := splitFilenameDashParts(name)
	if len(parts) == 3 {
		if series, number, display, ok := parseSeriesLabel(parts[1]); ok {
			metadata.Title = parts[0]
			metadata.Series = series
			metadata.SeriesNumber = number
			metadata.SeriesNumberDisplay = display
			metadata.Authors = append(metadata.Authors, parts[2])
			return
		}
	}
	if title, author, ok := splitTitleAndAuthor(name); ok {
		metadata.Title = title
		metadata.Authors = append(metadata.Authors, author)
		return
	}

	// Pattern: "Title (Author)"
	if match := findParenthesesContent(name); match != "" {
		metadata.Authors = append(metadata.Authors, match)
		metadata.Title = strings.TrimSpace(strings.Replace(name, "("+match+")", "", 1))
		return
	}

	metadata.Title = name
}

func parseAuthorFirstFilename(name string, metadata *BookMetadata) {
	// Historical pattern: "Author - Title" or "Author - Series - Title"
	if parts := strings.SplitN(name, " - ", 3); len(parts) >= 2 {
		if len(parts) == 3 {
			if series, number, display, ok := parseSeriesLabel(parts[1]); ok {
				metadata.Series = series
				metadata.SeriesNumber = number
				metadata.SeriesNumberDisplay = display
			} else {
				metadata.Series = strings.TrimSpace(parts[1])
			}
			metadata.Title = strings.TrimSpace(parts[2])
		} else {
			metadata.Title = strings.TrimSpace(parts[1])
		}
		metadata.Authors = append(metadata.Authors, strings.TrimSpace(parts[0]))
		return
	}

	if match := findParenthesesContent(name); match != "" {
		metadata.Authors = append(metadata.Authors, match)
		metadata.Title = strings.TrimSpace(strings.Replace(name, "("+match+")", "", 1))
		return
	}

	if series, number, display, title, ok := parseSeriesTitlePattern(name); ok {
		metadata.Series = series
		metadata.SeriesNumber = number
		metadata.SeriesNumberDisplay = display
		metadata.Title = title
		return
	}

	metadata.Title = name
}

func splitFilenameDashParts(name string) []string {
	raw := strings.Split(name, " - ")
	parts := make([]string, 0, len(raw))
	for _, part := range raw {
		part = strings.TrimSpace(part)
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

func splitTitleAndAuthor(name string) (string, string, bool) {
	idx := strings.LastIndex(name, " - ")
	if idx <= 0 {
		return "", "", false
	}
	title := strings.TrimSpace(name[:idx])
	author := strings.TrimSpace(name[idx+3:])
	if title == "" || author == "" {
		return "", "", false
	}
	return title, author, true
}

// FilenameOrderCorrection reports which title/author fields still match the
// historical "Author - Title" filename parse and should be rewritten using
// the current "Title - Author" convention. Fields that no longer match are
// treated as user- or provider-updated and left unchanged.
func FilenameOrderCorrection(path, title string, authors []string) (string, []string, bool, bool) {
	legacy := extractFromFilenameAuthorFirst(path)
	// This migration compares the two historical dash conventions. Keep it
	// isolated from the newer shared parser used by current imports.
	corrected := parseFilenameMetadata(path, true)

	updateTitle := false
	newTitle := ""
	if filenameFieldEqual(title, legacy.Title) {
		if candidate := strings.TrimSpace(corrected.Title); candidate != "" && !filenameFieldEqual(title, candidate) {
			updateTitle = true
			newTitle = candidate
		}
	}

	updateAuthors := false
	var newAuthors []string
	if sameAuthorsFold(authors, legacy.Authors) && len(corrected.Authors) > 0 && !sameAuthorsFold(authors, corrected.Authors) {
		updateAuthors = true
		newAuthors = append([]string{}, corrected.Authors...)
	}

	return newTitle, newAuthors, updateTitle, updateAuthors
}

func filenameFieldEqual(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

func sameAuthorsFold(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if !filenameFieldEqual(left[i], right[i]) {
			return false
		}
	}
	return true
}

func extractTitleFromFilename(filePath string) string {
	return extractFromFilename(filePath).Title
}

func findParenthesesContent(s string) string {
	start := strings.Index(s, "(")
	end := strings.Index(s, ")")
	if start >= 0 && end > start {
		return s[start+1 : end]
	}
	return ""
}

func parseSeriesTitlePattern(s string) (string, float64, string, string, bool) {
	parts := strings.SplitN(s, " - ", 2)
	if len(parts) != 2 {
		return "", 0, "", "", false
	}

	prefix := strings.TrimSpace(parts[0])
	title := strings.TrimSpace(parts[1])
	if prefix == "" || title == "" {
		return "", 0, "", "", false
	}

	series, number, display, ok := parseSeriesLabel(prefix)
	if !ok {
		return "", 0, "", "", false
	}
	return series, number, display, title, true
}

func parseSeriesLabel(label string) (string, float64, string, bool) {
	label = strings.TrimSpace(label)
	fields := strings.Fields(label)
	if len(fields) == 0 {
		return "", 0, "", false
	}

	candidate := strings.Trim(fields[len(fields)-1], "#.()[]{}")
	number, display, err := seriesnum.Parse(candidate)
	if err != nil || number == 0 {
		return "", 0, "", false
	}

	series := strings.TrimSpace(strings.TrimSuffix(label, fields[len(fields)-1]))
	series = strings.TrimSpace(strings.TrimRight(series, "#:"))
	if series == "" {
		return "", 0, "", false
	}
	return series, number, display, true
}

// SaveCover saves the cover image to disk
func SaveCover(coverData []byte, coversPath string, bookID int64) (string, error) {
	if len(coverData) == 0 {
		return "", nil
	}

	// Determine format from header
	format := "webp"
	if len(coverData) >= 3 && coverData[0] == 0xFF && coverData[1] == 0xD8 {
		format = "jpg"
	} else if len(coverData) >= 8 && string(coverData[:8]) == "\x89PNG\r\n\x1a\n" {
		format = "png"
	} else if len(coverData) >= 6 && (string(coverData[:6]) == "GIF87a" || string(coverData[:6]) == "GIF89a") {
		format = "gif"
	}

	filename := fmt.Sprintf("%d.%s", bookID, format)
	coverPath := filepath.Join(coversPath, filename)

	if err := os.MkdirAll(coversPath, 0755); err != nil {
		return "", fmt.Errorf("failed to create covers directory: %w", err)
	}

	if err := os.WriteFile(coverPath, coverData, 0644); err != nil {
		return "", fmt.Errorf("failed to save cover: %w", err)
	}

	return coverPath, nil
}

// LoadSidecar loads sidecar metadata file if it exists
func LoadSidecar(bookDir string, baseName string) (*BookMetadata, error) {
	// Try .cryptorum-metadata.json first, then .grimmory-metadata.json
	for _, name := range []string{".cryptorum-metadata.json", ".grimmory-metadata.json"} {
		sidecarPath := filepath.Join(bookDir, baseName+name)
		if _, err := os.Stat(sidecarPath); err == nil {
			data, err := os.ReadFile(sidecarPath)
			if err != nil {
				return nil, err
			}

			var metadata BookMetadata
			if err := json.Unmarshal(data, &metadata); err != nil {
				return nil, err
			}

			slog.Info("Loaded sidecar metadata", "path", sidecarPath)
			return &metadata, nil
		}
	}
	return nil, nil
}
