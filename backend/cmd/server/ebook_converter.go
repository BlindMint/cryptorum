package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"cryptorum/internal/mediatool"

	"github.com/microcosm-cc/bluemonday"
)

type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newKeyedMutex() *keyedMutex {
	return &keyedMutex{locks: make(map[string]*sync.Mutex)}
}

func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	m, ok := k.locks[key]
	if !ok {
		m = &sync.Mutex{}
		k.locks[key] = m
	}
	k.mu.Unlock()
	m.Lock()
	return m.Unlock
}

var processedBookLocks = newKeyedMutex()

// ConversionResult is the canonical processed representation for text-first ebooks.
type ConversionResult struct {
	HTMLContent string
	PlainText   string
	TOC         []TocItem
	CSSPath     string
	EPUBPath    string
	Metadata    BookMetadata
}

// BookMetadata extracted from content.opf.
type BookMetadata struct {
	Title    string
	Creator  string
	Language string
}

type textBookCachePaths struct {
	BaseDir        string
	NormalizedEPUB string
	ExplodedDir    string
	HTMLCachePath  string
	TextCachePath  string
	TocCachePath   string
	MetaCachePath  string
	CSSCachePath   string
	VersionPath    string
}

const processedTextBookCacheVersion = "3"

type epubContainerDocument struct {
	Rootfiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

// NCXDocument represents the structure of toc.ncx.
type NCXDocument struct {
	XMLName xml.Name `xml:"ncx"`
	NavMap  NavMap   `xml:"navMap"`
}

type NavMap struct {
	NavPoints []NavPoint `xml:"navPoint"`
}

type NavPoint struct {
	ID        string     `xml:"id,attr"`
	PlayOrder string     `xml:"playOrder,attr"`
	NavLabel  NavLabel   `xml:"navLabel"`
	Content   Content    `xml:"content"`
	Children  []NavPoint `xml:"navPoint"`
}

type NavLabel struct {
	Text string `xml:"text"`
}

type Content struct {
	Src string `xml:"src,attr"`
}

// OPFDocument represents content.opf structure (simplified).
type OPFDocument struct {
	XMLName  xml.Name    `xml:"package"`
	Metadata OPFMetadata `xml:"metadata"`
	Manifest Manifest    `xml:"manifest"`
	Spine    Spine       `xml:"spine"`
}

type OPFMetadata struct {
	Title    []string `xml:"title"`
	Creator  []string `xml:"creator"`
	Language []string `xml:"language"`
}

type Manifest struct {
	Items []ManifestItem `xml:"item"`
}

type ManifestItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

type Spine struct {
	ItemRefs []ItemRef `xml:"itemref"`
}

type ItemRef struct {
	IDRef string `xml:"idref,attr"`
}

var supportedTextBookFormats = map[string]bool{
	"epub": true, "azw3": true, "azw4": true, "mobi": true,
	"fb2": true, "docx": true, "html": true,
	"rtf": true, "txt": true, "text": true, "odt": true,
	"pdb": true, "lrf": true,
}

func isSupportedTextBookFormat(format string) bool {
	return supportedTextBookFormats[strings.ToLower(format)]
}

func getTextBookCachePaths(bookID, format, sourcePath string) textBookCachePaths {
	cacheKey := strings.TrimSpace(bookID)
	if normalized := normalizeBookFormatKey(format); normalized != "" {
		cacheKey = cacheKey + "-" + normalized
	}
	if sourcePath != "" {
		digest := sha256.Sum256([]byte(filepath.Clean(sourcePath)))
		cacheKey = fmt.Sprintf("%s-%x", cacheKey, digest[:6])
	}
	baseDir := filepath.Join(appConfig.GetBookCachePath(), cacheKey)
	return textBookCachePaths{
		BaseDir:        baseDir,
		NormalizedEPUB: filepath.Join(baseDir, "canonical", "book.epub"),
		ExplodedDir:    filepath.Join(baseDir, "canonical", "exploded"),
		HTMLCachePath:  filepath.Join(baseDir, "content.html"),
		TextCachePath:  filepath.Join(baseDir, "content.txt"),
		TocCachePath:   filepath.Join(baseDir, "toc.json"),
		MetaCachePath:  filepath.Join(baseDir, "metadata.json"),
		CSSCachePath:   filepath.Join(baseDir, "styles.css"),
		VersionPath:    filepath.Join(baseDir, "cache-version"),
	}
}

func normalizeBookFormatKey(format string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	format = strings.TrimPrefix(format, ".")
	format = strings.ReplaceAll(format, string(filepath.Separator), "-")
	format = strings.ReplaceAll(format, " ", "-")
	return format
}

func ensureProcessedTextBook(bookID, filePath, format string) (*ConversionResult, error) {
	paths := getTextBookCachePaths(bookID, format, filePath)

	if isProcessedTextBookCacheValid(paths, filePath) {
		result, err := loadProcessedTextBook(paths)
		if err == nil && hasUsableProcessedContent(result) {
			return result, nil
		}
	}

	unlock := processedBookLocks.lock(paths.BaseDir)
	defer unlock()

	// Re-check cache after acquiring per-book lock so concurrent callers
	// reuse the result computed by the first request.
	if isProcessedTextBookCacheValid(paths, filePath) {
		result, err := loadProcessedTextBook(paths)
		if err == nil && hasUsableProcessedContent(result) {
			return result, nil
		}
	}

	return processTextBook(bookID, filePath, format, paths)
}

func isProcessedTextBookCacheValid(paths textBookCachePaths, sourcePath string) bool {
	requiredPaths := []string{
		paths.HTMLCachePath,
		paths.TextCachePath,
		paths.TocCachePath,
		paths.MetaCachePath,
		paths.CSSCachePath,
		paths.VersionPath,
	}

	var newestCacheModTime int64
	for _, p := range requiredPaths {
		info, err := os.Stat(p)
		if err != nil {
			return false
		}
		if info.ModTime().Unix() > newestCacheModTime {
			newestCacheModTime = info.ModTime().Unix()
		}
	}
	if info, err := os.Stat(paths.NormalizedEPUB); err == nil && info.ModTime().Unix() > newestCacheModTime {
		newestCacheModTime = info.ModTime().Unix()
	}

	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return false
	}
	version, err := os.ReadFile(paths.VersionPath)
	if err != nil || strings.TrimSpace(string(version)) != processedTextBookCacheVersion {
		return false
	}

	return newestCacheModTime >= sourceInfo.ModTime().Unix()
}

func loadProcessedTextBook(paths textBookCachePaths) (*ConversionResult, error) {
	htmlContent, err := os.ReadFile(paths.HTMLCachePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read cached HTML: %w", err)
	}

	plainText, err := os.ReadFile(paths.TextCachePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read cached text: %w", err)
	}

	var toc []TocItem
	if data, err := os.ReadFile(paths.TocCachePath); err == nil {
		_ = json.Unmarshal(data, &toc)
	}

	var metadata BookMetadata
	if data, err := os.ReadFile(paths.MetaCachePath); err == nil {
		_ = json.Unmarshal(data, &metadata)
	}

	epubPath := ""
	if info, err := os.Stat(paths.NormalizedEPUB); err == nil && !info.IsDir() {
		epubPath = paths.NormalizedEPUB
	}

	return &ConversionResult{
		HTMLContent: string(htmlContent),
		PlainText:   string(plainText),
		TOC:         toc,
		CSSPath:     paths.CSSCachePath,
		EPUBPath:    epubPath,
		Metadata:    metadata,
	}, nil
}

func processTextBook(bookID, filePath, format string, paths textBookCachePaths) (*ConversionResult, error) {
	if err := os.MkdirAll(filepath.Dir(paths.NormalizedEPUB), 0755); err != nil {
		return nil, fmt.Errorf("failed to create cache directories: %w", err)
	}

	if err := os.RemoveAll(paths.ExplodedDir); err != nil {
		return nil, fmt.Errorf("failed to clear old exploded cache: %w", err)
	}

	// Fast path: already an EPUB -> copy losslessly and parse directly without re-encoding.
	if strings.EqualFold(strings.TrimSpace(format), "epub") {
		if err := copyFileAtomically(filePath, paths.NormalizedEPUB); err == nil {
			if err := unzipEPUB(paths.NormalizedEPUB, paths.ExplodedDir); err == nil {
				if result, buildErr := buildConversionResultFromExploded(bookID, paths); buildErr == nil && hasUsableProcessedContent(result) {
					return writeProcessedTextBookCache(result, paths)
				}
			}
			_ = os.RemoveAll(paths.ExplodedDir)
		}
	}

	if err := convertEbookContext(context.Background(), filePath, paths.NormalizedEPUB); err != nil {
		result, fallbackErr := buildPlainTextFallbackResult(filePath, paths, BookMetadata{})
		if fallbackErr == nil {
			return writeProcessedTextBookCache(result, paths)
		}
		return nil, err
	}

	if err := unzipEPUB(paths.NormalizedEPUB, paths.ExplodedDir); err != nil {
		return nil, fmt.Errorf("failed to explode normalized epub: %w", err)
	}

	result, err := buildConversionResultFromExploded(bookID, paths)
	if err != nil {
		return nil, err
	}

	if !hasUsableProcessedContent(result) {
		if fallbackResult, fallbackErr := buildPlainTextFallbackResult(filePath, paths, result.Metadata); fallbackErr == nil {
			result = fallbackResult
		}
	}

	return writeProcessedTextBookCache(result, paths)
}

func copyFileAtomically(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".copy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func writeFileAtomically(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func writeProcessedTextBookCache(result *ConversionResult, paths textBookCachePaths) (*ConversionResult, error) {
	if !hasUsableProcessedContent(result) {
		return nil, fmt.Errorf("converted book did not contain readable text")
	}
	if result.CSSPath == "" {
		result.CSSPath = paths.CSSCachePath
	}
	if _, err := os.Stat(result.CSSPath); err != nil {
		if writeErr := writeFileAtomically(result.CSSPath, []byte("/* No preserved styles available */"), 0o644); writeErr != nil {
			return nil, fmt.Errorf("failed to write CSS cache: %w", writeErr)
		}
	}
	if err := writeFileAtomically(paths.HTMLCachePath, []byte(result.HTMLContent), 0o644); err != nil {
		return nil, fmt.Errorf("failed to write HTML cache: %w", err)
	}
	if err := writeFileAtomically(paths.TextCachePath, []byte(result.PlainText), 0o644); err != nil {
		return nil, fmt.Errorf("failed to write text cache: %w", err)
	}
	if tocData, err := json.Marshal(result.TOC); err == nil {
		_ = writeFileAtomically(paths.TocCachePath, tocData, 0o644)
	}
	if metaData, err := json.Marshal(result.Metadata); err == nil {
		_ = writeFileAtomically(paths.MetaCachePath, metaData, 0o644)
	}
	if err := writeFileAtomically(paths.VersionPath, []byte(processedTextBookCacheVersion), 0o644); err != nil {
		return nil, fmt.Errorf("failed to write cache version: %w", err)
	}

	return result, nil
}

func hasUsableProcessedContent(result *ConversionResult) bool {
	return result != nil &&
		strings.TrimSpace(result.HTMLContent) != "" &&
		strings.TrimSpace(result.PlainText) != ""
}

func buildPlainTextFallbackResult(filePath string, paths textBookCachePaths, metadata BookMetadata) (*ConversionResult, error) {
	rawText, err := convertBookToPlainText(filePath)
	if err != nil {
		return nil, err
	}
	plainText := normalizeSpeedReaderText(rawText)
	if strings.TrimSpace(plainText) == "" {
		return nil, fmt.Errorf("plain text fallback produced no readable text")
	}

	return &ConversionResult{
		HTMLContent: plainTextToHTML(rawText),
		PlainText:   plainText,
		TOC:         []TocItem{},
		CSSPath:     paths.CSSCachePath,
		EPUBPath:    paths.NormalizedEPUB,
		Metadata:    metadata,
	}, nil
}

func convertBookToPlainText(filePath string) (string, error) {
	return mediatool.EbookExtractText(context.Background(), filePath)
}

func plainTextToHTML(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}

	paragraphs := strings.Split(text, "\n\n")
	if len(paragraphs) == 1 {
		paragraphs = []string{text}
	}

	var sb strings.Builder
	for _, paragraph := range paragraphs {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		sb.WriteString("<p>")
		sb.WriteString(html.EscapeString(paragraph))
		sb.WriteString("</p>\n")
	}
	return sb.String()
}

func convertEbookContext(parentCtx context.Context, filePath, outputPath string) error {
	ext := filepath.Ext(outputPath)
	if ext == "" {
		ext = ".epub"
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(outputPath), ".convert-*"+ext)
	if err != nil {
		return fmt.Errorf("failed to create temporary conversion path: %w", err)
	}
	tmpOutput := tmpFile.Name()
	tmpFile.Close()
	_ = os.Remove(tmpOutput)

	log.Printf("Running cryptorum-media ebook-convert for %s -> %s\n", filePath, ext)
	if err := mediatool.EbookConvert(parentCtx, filePath, tmpOutput); err != nil {
		_ = os.Remove(tmpOutput)
		return err
	}

	if err := os.Rename(tmpOutput, outputPath); err != nil {
		_ = os.Remove(tmpOutput)
		return fmt.Errorf("failed to finalize converted ebook: %w", err)
	}

	return nil
}

const (
	maxEPUBEntries    = 10_000
	maxEPUBEntryBytes = 64 << 20
	maxEPUBTotalBytes = 512 << 20
)

func resolveContainedPath(rootDir, baseDir, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", fmt.Errorf("empty relative path")
	}
	if unescaped, err := url.PathUnescape(relPath); err == nil {
		relPath = unescaped
	}
	cleanedRoot := filepath.Clean(rootDir)
	joined := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(relPath)))
	if joined != cleanedRoot && !strings.HasPrefix(joined, cleanedRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes exploded EPUB root: %s", relPath)
	}
	return joined, nil
}

func unzipEPUB(epubPath, destDir string) error {
	reader, err := zip.OpenReader(epubPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	if len(reader.File) > maxEPUBEntries {
		return fmt.Errorf("epub archive has too many entries (%d > %d)", len(reader.File), maxEPUBEntries)
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}

	cleanDest := filepath.Clean(destDir)
	var totalBytes int64
	for _, f := range reader.File {
		targetPath := filepath.Join(destDir, f.Name)
		cleanTarget := filepath.Clean(targetPath)
		if !strings.HasPrefix(cleanTarget, cleanDest+string(filepath.Separator)) && cleanTarget != cleanDest {
			return fmt.Errorf("invalid zip path: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanTarget, 0755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(cleanTarget), 0755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		dst, err := os.Create(cleanTarget)
		if err != nil {
			rc.Close()
			return err
		}
		remaining := int64(maxEPUBTotalBytes) - totalBytes
		if remaining < 0 {
			remaining = 0
		}
		limit := int64(maxEPUBEntryBytes)
		if remaining < limit {
			limit = remaining
		}
		written, err := io.Copy(dst, io.LimitReader(rc, limit+1))
		dst.Close()
		rc.Close()
		if err != nil {
			_ = os.Remove(cleanTarget)
			return err
		}
		if written > limit {
			_ = os.Remove(cleanTarget)
			return fmt.Errorf("epub archive exceeds extraction size limit")
		}
		totalBytes += written
	}

	return nil
}

func buildConversionResultFromExploded(bookID string, paths textBookCachePaths) (*ConversionResult, error) {
	opfPath, pkg, err := loadExplodedOPF(paths.ExplodedDir)
	if err != nil {
		return nil, err
	}

	metadata := extractMetadataFromOPF(pkg)

	htmlContent, plainText, fileAnchors, err := aggregateSpineContent(paths.ExplodedDir, opfPath, pkg, bookID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(htmlContent) == "" || strings.TrimSpace(plainText) == "" {
		htmlContent, plainText = aggregateAllHTMLContent(paths.ExplodedDir, bookID)
	}

	toc, err := buildTOC(paths.ExplodedDir, opfPath, pkg, htmlContent, fileAnchors)
	if err != nil {
		log.Printf("Warning: failed to build TOC: %v\n", err)
		toc = []TocItem{}
	}

	cssPath, err := buildCombinedStylesheet(paths.ExplodedDir, opfPath, pkg, paths.CSSCachePath, bookID)
	if err != nil {
		log.Printf("Warning: failed to build combined stylesheet: %v\n", err)
		cssPath = paths.CSSCachePath
		_ = os.WriteFile(cssPath, []byte("/* No preserved styles available */"), 0644)
	}

	return &ConversionResult{
		HTMLContent: htmlContent,
		PlainText:   plainText,
		TOC:         toc,
		CSSPath:     cssPath,
		EPUBPath:    paths.NormalizedEPUB,
		Metadata:    metadata,
	}, nil
}

func loadExplodedOPF(explodedDir string) (string, *OPFDocument, error) {
	containerPath := filepath.Join(explodedDir, "META-INF", "container.xml")
	data, err := os.ReadFile(containerPath)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read container.xml: %w", err)
	}

	var container epubContainerDocument
	if err := xml.Unmarshal(data, &container); err != nil {
		return "", nil, fmt.Errorf("failed to parse container.xml: %w", err)
	}
	if len(container.Rootfiles) == 0 {
		return "", nil, fmt.Errorf("no rootfile found in container.xml")
	}

	opfPath, err := resolveContainedPath(explodedDir, explodedDir, container.Rootfiles[0].FullPath)
	if err != nil {
		return "", nil, fmt.Errorf("invalid OPF path in container.xml: %w", err)
	}
	opfData, err := os.ReadFile(opfPath)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read OPF file: %w", err)
	}

	var pkg OPFDocument
	if err := xml.Unmarshal(opfData, &pkg); err != nil {
		return "", nil, fmt.Errorf("failed to parse OPF XML: %w", err)
	}

	return opfPath, &pkg, nil
}

func extractMetadataFromOPF(pkg *OPFDocument) BookMetadata {
	metadata := BookMetadata{}
	if len(pkg.Metadata.Title) > 0 {
		metadata.Title = pkg.Metadata.Title[0]
	}
	if len(pkg.Metadata.Creator) > 0 {
		metadata.Creator = pkg.Metadata.Creator[0]
	}
	if len(pkg.Metadata.Language) > 0 {
		metadata.Language = pkg.Metadata.Language[0]
	}
	return metadata
}

func aggregateSpineContent(explodedDir, opfPath string, pkg *OPFDocument, bookID string) (string, string, map[string]string, error) {
	manifest := make(map[string]ManifestItem)
	for _, item := range pkg.Manifest.Items {
		manifest[item.ID] = item
	}

	type spineSection struct {
		anchorID    string
		sectionPath string
	}

	opfDir := filepath.Dir(opfPath)
	fileAnchors := make(map[string]string)
	sections := make([]spineSection, 0, len(pkg.Spine.ItemRefs))

	for idx, ref := range pkg.Spine.ItemRefs {
		item, ok := manifest[ref.IDRef]
		if !ok || !isHTMLMediaType(item.MediaType) {
			continue
		}

		sectionPath, err := resolveContainedPath(explodedDir, opfDir, item.Href)
		if err != nil {
			continue
		}

		anchorID := fmt.Sprintf("spine-section-%d", idx+1)
		if relFile, relErr := filepath.Rel(explodedDir, sectionPath); relErr == nil {
			fileAnchors[filepath.ToSlash(filepath.Clean(relFile))] = anchorID
		}
		sections = append(sections, spineSection{
			anchorID:    anchorID,
			sectionPath: sectionPath,
		})
	}

	var combinedHTML strings.Builder
	var plainText strings.Builder

	for _, sec := range sections {
		data, err := os.ReadFile(sec.sectionPath)
		if err != nil {
			continue
		}

		bodyContent := extractBodyContent(string(data))
		sectionDirRel, err := filepath.Rel(explodedDir, filepath.Dir(sec.sectionPath))
		if err != nil {
			sectionDirRel = ""
		}

		rewrittenBody := sanitizeContinuousHTML(rewriteHTMLResourcePaths(bodyContent, bookID, filepath.ToSlash(sectionDirRel), fileAnchors))
		combinedHTML.WriteString(fmt.Sprintf(`<section id="%s">`, sec.anchorID))
		combinedHTML.WriteString(rewrittenBody)
		combinedHTML.WriteString("</section>\n")
		plainText.WriteString(stripHTMLTags(rewrittenBody))
		plainText.WriteString(" ")
	}

	return combinedHTML.String(), strings.Join(strings.Fields(plainText.String()), " "), fileAnchors, nil
}

func aggregateAllHTMLContent(explodedDir, bookID string) (string, string) {
	var files []string
	if err := filepath.WalkDir(explodedDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if isHTMLLikePath(strings.ToLower(path)) {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return "", ""
	}

	sort.Strings(files)
	fileAnchors := make(map[string]string, len(files))
	for idx, sectionPath := range files {
		if relFile, relErr := filepath.Rel(explodedDir, sectionPath); relErr == nil {
			fileAnchors[filepath.ToSlash(filepath.Clean(relFile))] = fmt.Sprintf("spine-section-%d", idx+1)
		}
	}

	var combinedHTML strings.Builder
	var plainText strings.Builder

	for idx, sectionPath := range files {
		data, err := os.ReadFile(sectionPath)
		if err != nil {
			continue
		}
		bodyContent := extractBodyContent(string(data))
		sectionDirRel, err := filepath.Rel(explodedDir, filepath.Dir(sectionPath))
		if err != nil {
			sectionDirRel = ""
		}
		anchorID := fmt.Sprintf("spine-section-%d", idx+1)
		rewrittenBody := sanitizeContinuousHTML(rewriteHTMLResourcePaths(bodyContent, bookID, filepath.ToSlash(sectionDirRel), fileAnchors))
		combinedHTML.WriteString(fmt.Sprintf(`<section id="%s">`, anchorID))
		combinedHTML.WriteString(rewrittenBody)
		combinedHTML.WriteString("</section>\n")
		plainText.WriteString(stripHTMLTags(rewrittenBody))
		plainText.WriteString(" ")
	}

	return combinedHTML.String(), strings.Join(strings.Fields(plainText.String()), " ")
}

func buildTOC(explodedDir, opfPath string, pkg *OPFDocument, htmlContent string, fileAnchors map[string]string) ([]TocItem, error) {
	opfDir := filepath.Dir(opfPath)
	manifest := make(map[string]ManifestItem)
	for _, item := range pkg.Manifest.Items {
		manifest[item.ID] = item
	}

	for _, item := range pkg.Manifest.Items {
		if strings.Contains(item.MediaType, "ncx") {
			ncxPath, err := resolveContainedPath(explodedDir, opfDir, item.Href)
			if err != nil {
				continue
			}
			if toc, err := parseNCXFile(explodedDir, ncxPath, fileAnchors); err == nil {
				return toc, nil
			}
		}
	}

	for _, item := range pkg.Manifest.Items {
		if strings.Contains(item.Properties, "nav") || strings.Contains(item.Href, "nav") {
			navPath, err := resolveContainedPath(explodedDir, opfDir, item.Href)
			if err != nil {
				continue
			}
			if toc, err := parseNavDocument(explodedDir, navPath, fileAnchors); err == nil && len(toc) > 0 {
				return toc, nil
			}
		}
	}

	return extractTocFromHTML(htmlContent), nil
}

func parseNCXFile(explodedDir, ncxPath string, fileAnchors map[string]string) ([]TocItem, error) {
	data, err := os.ReadFile(ncxPath)
	if err != nil {
		return nil, err
	}

	var ncx NCXDocument
	if err := xml.Unmarshal(data, &ncx); err != nil {
		return nil, err
	}

	return buildTocFromNavPoints(explodedDir, filepath.Dir(ncxPath), ncx.NavMap.NavPoints, 1, fileAnchors), nil
}

func buildTocFromNavPoints(explodedDir, baseDir string, navPoints []NavPoint, level int, fileAnchors map[string]string) []TocItem {
	var toc []TocItem
	for _, np := range navPoints {
		item := TocItem{
			ID:    resolveTOCID(explodedDir, baseDir, np.Content.Src, fileAnchors),
			Label: strings.TrimSpace(np.NavLabel.Text),
			Level: level,
		}
		if len(np.Children) > 0 {
			item.Children = buildTocFromNavPoints(explodedDir, baseDir, np.Children, level+1, fileAnchors)
		}
		toc = append(toc, item)
	}
	return toc
}

func resolveTOCID(explodedDir, baseDir, src string, fileAnchors map[string]string) string {
	if id := sanitizeTOCID(src); id != "" {
		return id
	}
	if len(fileAnchors) == 0 {
		return ""
	}
	filePart := src
	if idx := strings.Index(filePart, "#"); idx >= 0 {
		filePart = filePart[:idx]
	}
	resolved, err := resolveContainedPath(explodedDir, baseDir, filePart)
	if err != nil {
		return ""
	}
	if rel, err := filepath.Rel(explodedDir, resolved); err == nil {
		if anchor, ok := fileAnchors[filepath.ToSlash(filepath.Clean(rel))]; ok {
			return anchor
		}
	}
	return ""
}

func sanitizeTOCID(src string) string {
	if idx := strings.Index(src, "#"); idx >= 0 && idx+1 < len(src) {
		return src[idx+1:]
	}
	return ""
}

var (
	epubNavRe              = regexp.MustCompile(`(?is)<nav[^>]*?>.*?<ol>(.*?)</ol>.*?</nav>`)
	epubNavLiRe            = regexp.MustCompile(`(?is)<li[^>]*>.*?<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>.*?</li>`)
	htmlAttrRe             = regexp.MustCompile(`(?i)(src|href)=("([^"]+)"|'([^']+)')`)
	cssURLRe               = regexp.MustCompile(`url\(([^)]+)\)`)
	cssImportRe            = regexp.MustCompile(`(?is)@import\s+[^;]+;?`)
	cssDangerousPropertyRe = regexp.MustCompile(`(?is)(behavior|-moz-binding)\s*:\s*[^;]+;?`)
	cssExpressionRe        = regexp.MustCompile(`(?is)expression\s*\([^)]*\)`)
	htmlBodyOpenRe         = regexp.MustCompile(`(?i)<body(?:\s[^>]*)?>`)
	htmlBodyCloseRe        = regexp.MustCompile(`(?i)</body\s*>`)
)

func parseNavDocument(explodedDir, navPath string, fileAnchors map[string]string) ([]TocItem, error) {
	data, err := os.ReadFile(navPath)
	if err != nil {
		return nil, err
	}

	content := string(data)
	navMatch := epubNavRe.FindStringSubmatch(content)
	if len(navMatch) < 2 {
		return nil, fmt.Errorf("no nav ol found")
	}

	baseDir := filepath.Dir(navPath)
	var toc []TocItem
	for _, match := range epubNavLiRe.FindAllStringSubmatch(navMatch[1], -1) {
		label := strings.TrimSpace(stripHTMLTags(match[2]))
		if label == "" {
			continue
		}
		toc = append(toc, TocItem{
			ID:    resolveTOCID(explodedDir, baseDir, match[1], fileAnchors),
			Label: label,
			Level: 1,
		})
	}

	return toc, nil
}

func buildCombinedStylesheet(explodedDir, opfPath string, pkg *OPFDocument, outputPath, bookID string) (string, error) {
	opfDir := filepath.Dir(opfPath)
	var cssFiles []string

	for _, item := range pkg.Manifest.Items {
		if strings.Contains(strings.ToLower(item.MediaType), "css") || strings.HasSuffix(strings.ToLower(item.Href), ".css") {
			if cssPath, err := resolveContainedPath(explodedDir, opfDir, item.Href); err == nil {
				cssFiles = append(cssFiles, cssPath)
			}
		}
	}

	sort.Strings(cssFiles)

	var combined bytes.Buffer
	for _, cssFile := range cssFiles {
		data, err := os.ReadFile(cssFile)
		if err != nil {
			continue
		}

		sectionDirRel, err := filepath.Rel(explodedDir, filepath.Dir(cssFile))
		if err != nil {
			sectionDirRel = ""
		}

		combined.WriteString(sanitizeContinuousCSS(rewriteCSSResourcePaths(string(data), bookID, filepath.ToSlash(sectionDirRel))))
		combined.WriteString("\n")
	}

	if combined.Len() == 0 {
		combined.WriteString("/* No preserved styles available */")
	}

	if err := os.WriteFile(outputPath, combined.Bytes(), 0644); err != nil {
		return "", err
	}

	return outputPath, nil
}

func isHTMLMediaType(mediaType string) bool {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if idx := strings.Index(mediaType, ";"); idx >= 0 {
		mediaType = strings.TrimSpace(mediaType[:idx])
	}
	return mediaType == "text/html" || mediaType == "application/xhtml+xml" || mediaType == "application/x-dtbook+xml"
}

func rewriteHTMLResourcePaths(content, bookID, sectionDir string, fileAnchors map[string]string) string {
	return htmlAttrRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := htmlAttrRe.FindStringSubmatch(match)
		if len(sub) < 5 {
			return match
		}

		attr := sub[1]
		rawValue := strings.TrimSpace(sub[3])
		quote := `"`
		if rawValue == "" {
			rawValue = strings.TrimSpace(sub[4])
			quote = `'`
		}

		lower := strings.ToLower(rawValue)
		if strings.HasPrefix(lower, "http://") ||
			strings.HasPrefix(lower, "https://") ||
			strings.HasPrefix(lower, "mailto:") {
			if strings.EqualFold(attr, "href") {
				return match
			}
			return fmt.Sprintf(`%s=%s%s`, attr, quote, quote)
		}
		if strings.HasPrefix(lower, "data:") ||
			strings.HasPrefix(lower, "javascript:") {
			return fmt.Sprintf(`%s=%s%s`, attr, quote, quote)
		}
		if strings.HasPrefix(lower, "#") {
			if strings.EqualFold(attr, "href") {
				return match
			}
			return fmt.Sprintf(`%s=%s%s`, attr, quote, quote)
		}
		if strings.HasPrefix(lower, "tel:") && strings.EqualFold(attr, "href") {
			return match
		}

		pathPart, fragment, hasFragment := strings.Cut(rawValue, "#")
		pathOnly, _, _ := strings.Cut(pathPart, "?")
		lowerPathOnly := strings.ToLower(strings.TrimSpace(pathOnly))

		if strings.HasSuffix(lowerPathOnly, ".css") {
			return fmt.Sprintf(`%s=%s/api/books/%s/continuous/styles%s`, attr, quote, bookID, quote)
		}

		if strings.EqualFold(attr, "href") {
			anchorID := lookupSpineAnchor(sectionDir, pathOnly, fileAnchors)
			if isHTMLLikePath(lowerPathOnly) || anchorID != "" {
				frag := strings.TrimSpace(fragment)
				if hasFragment && frag != "" {
					return fmt.Sprintf(`%s=%s#%s%s`, attr, quote, frag, quote)
				}
				if anchorID != "" {
					return fmt.Sprintf(`%s=%s#%s%s`, attr, quote, anchorID, quote)
				}
				return fmt.Sprintf(`%s=%s#%s`, attr, quote, quote)
			}
		} else if isHTMLLikePath(lowerPathOnly) {
			return match
		}

		cleanPath := normalizeRelativeAssetPath(sectionDir, rawValue)
		return fmt.Sprintf(`%s=%s/api/books/%s/continuous/media/%s%s`, attr, quote, bookID, cleanPath, quote)
	})
}

func lookupSpineAnchor(sectionDir, pathOnly string, fileAnchors map[string]string) string {
	if len(fileAnchors) == 0 || strings.TrimSpace(pathOnly) == "" {
		return ""
	}
	cleanPath := normalizeRelativeAssetPath(sectionDir, pathOnly)
	if anchor, ok := fileAnchors[cleanPath]; ok {
		return anchor
	}
	if unescaped, err := url.PathUnescape(pathOnly); err == nil && unescaped != pathOnly {
		cleanUnescaped := normalizeRelativeAssetPath(sectionDir, unescaped)
		if anchor, ok := fileAnchors[cleanUnescaped]; ok {
			return anchor
		}
	}
	return ""
}

func rewriteCSSResourcePaths(content, bookID, sectionDir string) string {
	return cssURLRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := cssURLRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}

		raw := strings.TrimSpace(sub[1])
		raw = strings.Trim(raw, `"'`)
		lower := strings.ToLower(raw)
		if raw == "" ||
			strings.HasPrefix(lower, "http://") ||
			strings.HasPrefix(lower, "https://") ||
			strings.HasPrefix(lower, "data:") ||
			strings.HasPrefix(lower, "javascript:") ||
			strings.HasPrefix(lower, "#") {
			return `url("")`
		}

		cleanPath := normalizeRelativeAssetPath(sectionDir, raw)
		return fmt.Sprintf(`url("/api/books/%s/continuous/media/%s")`, bookID, cleanPath)
	})
}

var continuousHTMLPolicy = buildContinuousHTMLPolicy()

func buildContinuousHTMLPolicy() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowStandardURLs()

	policy.AllowElements(
		"a", "abbr", "article", "aside", "b", "blockquote", "br", "caption", "cite", "code",
		"col", "colgroup", "dd", "del", "dfn", "div", "dl", "dt", "em", "figcaption", "figure",
		"h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "img", "ins", "kbd", "li", "main",
		"mark", "ol", "p", "pre", "q", "rp", "rt", "ruby", "s", "samp", "section", "small",
		"span", "strong", "sub", "sup", "table", "tbody", "td", "tfoot", "th", "thead", "tr",
		"u", "ul", "var",
	)
	policy.AllowAttrs("id", "class", "title", "lang", "dir").Globally()
	policy.AllowAttrs("href", "title").OnElements("a")
	policy.AllowAttrs("src", "alt", "title", "width", "height").OnElements("img")
	policy.AllowAttrs("colspan", "rowspan").OnElements("td", "th")
	policy.AllowAttrs("scope").OnElements("th")
	policy.AllowAttrs("start", "type").OnElements("ol")
	policy.AllowAttrs("type").OnElements("ul")

	return policy
}

func sanitizeContinuousHTML(content string) string {
	return continuousHTMLPolicy.Sanitize(content)
}

func sanitizeContinuousCSS(content string) string {
	content = cssImportRe.ReplaceAllString(content, "")
	content = cssDangerousPropertyRe.ReplaceAllString(content, "")
	content = cssExpressionRe.ReplaceAllString(content, "")
	return content
}

func normalizeRelativeAssetPath(baseDir, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	rawPath = strings.TrimPrefix(rawPath, "./")
	rawPath = filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, rawPath)))
	return strings.TrimPrefix(rawPath, "/")
}

func isHTMLLikePath(path string) bool {
	return strings.HasSuffix(path, ".html") || strings.HasSuffix(path, ".htm") || strings.HasSuffix(path, ".xhtml") || strings.HasSuffix(path, ".xml")
}

// extractBodyContent extracts content between <body> and </body> tags
// without slicing original UTF-8 strings by indices computed on strings.ToLower.
func extractBodyContent(content string) string {
	openLoc := htmlBodyOpenRe.FindStringIndex(content)
	if openLoc == nil {
		return content
	}
	closeMatches := htmlBodyCloseRe.FindAllStringIndex(content[openLoc[1]:], -1)
	if len(closeMatches) == 0 {
		return content[openLoc[1]:]
	}
	lastClose := closeMatches[len(closeMatches)-1]
	return content[openLoc[1] : openLoc[1]+lastClose[0]]
}
