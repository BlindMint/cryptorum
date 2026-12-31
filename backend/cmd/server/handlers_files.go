package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"cryptorum/internal/comicarchive"
	"cryptorum/internal/mediatool"
)

const (
	maxComicManifestCacheEntries = 512
	maxCbrPageBytes              = 64 << 20
	coverThumbTimeout            = 30 * time.Second
)

var coverThumbLocks = newKeyedMutex()

func formatContentDisposition(disposition, filename string) string {
	clean := filepath.Base(filename)
	if formatted := mime.FormatMediaType(disposition, map[string]string{"filename": clean}); formatted != "" {
		return formatted
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "").Replace(clean)
	return fmt.Sprintf(`%s; filename="%s"`, disposition, escaped)
}

func serveFileWithRange(w http.ResponseWriter, r *http.Request, filePath string) {
	file, err := os.Open(filePath)
	if err != nil {
		writeFileAccessError(w, availabilityForError(err))
		return
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		writeFileAccessError(w, availabilityForError(err))
		return
	}

	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", detectContentType(filePath))
	}
	w.Header().Set("Accept-Ranges", "bytes")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}

	http.ServeContent(w, r, stat.Name(), stat.ModTime(), file)
}

func detectContentType(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".pdf":
		return "application/pdf"
	case ".epub":
		return "application/epub+zip"
	case ".cbz":
		return "application/vnd.comicbook+zip"
	case ".cbr":
		return "application/vnd.comicbook-rar"
	case ".cb7":
		return "application/x-7z-compressed"
	case ".cbt":
		return "application/x-tar"
	case ".mobi", ".azw", ".azw3":
		return "application/x-mobipocket-ebook"
	case ".fb2":
		return "application/fb2+zip"
	case ".txt", ".text":
		return "text/plain; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".rtf":
		return "application/rtf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".odt":
		return "application/vnd.oasis.opendocument.text"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".m4b":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".opus":
		return "audio/opus"
	case ".aac":
		return "audio/aac"
	case ".wav":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

var coverThumbSizes = map[string]int{
	"small":  240,
	"medium": 360,
	"large":  520,
}

type cbzManifestEntry struct {
	Name             string
	ContentType      string
	UncompressedSize uint64
	CRC32            uint32
}

type cbzManifest struct {
	size    int64
	modTime int64
	entries []cbzManifestEntry
}

type archiveCommand struct {
	name string
	args func(filePath string, entryName string) []string
}

var cbzManifestCache = struct {
	sync.RWMutex
	items map[string]*cbzManifest
}{
	items: make(map[string]*cbzManifest),
}

var cbrManifestCache = struct {
	sync.RWMutex
	items map[string]*cbzManifest
}{
	items: make(map[string]*cbzManifest),
}

// osRemove wraps os.Remove for use across handler files
func osRemove(path string) error {
	return os.Remove(path)
}

func resolveCoverFile(bookID string) (string, int64, error) {
	var coverPath string
	var coverUpdatedOn int64
	err := appDB.QueryRow(`
		SELECT COALESCE(cover_path, ''), COALESCE(cover_updated_on, 0) FROM book_metadata WHERE book_id = ?
	`, bookID).Scan(&coverPath, &coverUpdatedOn)
	if err != nil && err != sql.ErrNoRows {
		return "", 0, err
	}

	if coverPath == "" {
		coversPath := appConfig.GetCoversPath()
		possiblePaths := []string{
			filepath.Join(coversPath, bookID+".webp"),
			filepath.Join(coversPath, bookID+".jpg"),
			filepath.Join(coversPath, bookID+".jpeg"),
			filepath.Join(coversPath, bookID+".png"),
			filepath.Join(coversPath, bookID+".gif"),
		}

		for _, path := range possiblePaths {
			if info, statErr := os.Stat(path); statErr == nil && !info.IsDir() {
				coverPath = path
				coverUpdatedOn = info.ModTime().Unix()
				break
			}
		}
	}

	if coverPath == "" {
		return "", 0, nil
	}

	coverPath = translateHostPathToContainerPath(coverPath)

	if info, statErr := os.Stat(coverPath); statErr == nil && !info.IsDir() {
		fileModTime := info.ModTime().Unix()
		if fileModTime > coverUpdatedOn {
			coverUpdatedOn = fileModTime
		}
	}

	return coverPath, coverUpdatedOn, nil
}

func serveCoverFile(w http.ResponseWriter, r *http.Request, bookID string, coverPath string, coverUpdatedOn int64) {
	if coverPath == "" {
		errorResponse(w, http.StatusNotFound, "Cover not found")
		return
	}

	w.Header().Set("ETag", fmt.Sprintf("\"cover-%s-%d\"", bookID, coverUpdatedOn))
	w.Header().Set("Last-Modified", time.Unix(coverUpdatedOn, 0).UTC().Format(http.TimeFormat))
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	http.ServeFile(w, r, coverPath)
}

func invalidateCoverThumbs(bookID int64) {
	if appConfig == nil {
		return
	}
	thumbDir := appConfig.GetThumbsPath()
	matches, err := filepath.Glob(filepath.Join(thumbDir, fmt.Sprintf("%d-*.jpg", bookID)))
	if err != nil {
		return
	}
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

func generateCoverThumb(parentCtx context.Context, sourcePath, thumbPath string, sizeName string) error {
	target, ok := coverThumbSizes[sizeName]
	if !ok {
		target = coverThumbSizes["medium"]
	}

	unlock := coverThumbLocks.lock(thumbPath)
	defer unlock()

	if parentCtx != nil && parentCtx.Err() != nil {
		return parentCtx.Err()
	}

	if err := os.MkdirAll(filepath.Dir(thumbPath), 0o755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(thumbPath), ".thumb-*.jpg")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	_ = os.Remove(tmpPath)

	baseCtx := parentCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, coverThumbTimeout)
	defer cancel()

	if err := mediatool.DefaultImagePool().Do(ctx, func(poolCtx context.Context) error {
		return mediatool.ImageThumb(poolCtx, sourcePath, tmpPath, target, target, 85)
	}); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("thumbnail generation failed: %w", err)
	}

	if err := os.Rename(tmpPath, thumbPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	return nil
}

// translateHostPathToContainerPath translates host filesystem paths to container paths
// using safe mount-prefix substitution only (never falling back to bare-filename walks).
func translateHostPathToContainerPath(filePath string) string {
	// If file exists at original path, return it unchanged
	if _, err := os.Stat(filePath); err == nil {
		return filePath
	}

	// Try to discover mount mappings from /proc/mounts
	mountMappings := getContainerMountMappings()

	for hostPath, containerPath := range mountMappings {
		cleanHost := filepath.Clean(hostPath)
		if cleanHost == "/" || strings.HasPrefix(cleanHost, "/dev/") {
			continue
		}
		if filePath == cleanHost || strings.HasPrefix(filePath, cleanHost+string(filepath.Separator)) {
			rel := strings.TrimPrefix(filePath, cleanHost)
			translatedPath := filepath.Join(containerPath, rel)
			if _, err := os.Stat(translatedPath); err == nil {
				return translatedPath
			}
		}
	}

	return filePath
}

// getContainerMountMappings reads /proc/mounts to discover host->container path mappings
func getContainerMountMappings() map[string]string {
	mappings := make(map[string]string)

	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return mappings
	}

	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}

		hostPath := fields[0]
		containerPath := fields[1]
		fstype := fields[2]

		// Only consider bind mounts and regular filesystems (ignore虚拟文件系统如proc, sysfs, tmpfs）
		// Common fstypes for bind mounts: ext4, xfs, btrfs, nfs, vfat, ntfs, etc.
		// Skip虚拟filesystems
		skipFstypes := map[string]bool{
			"proc": true, "sysfs": true, "devpts": true, "tmpfs": true,
			"devtmpfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
			"securityfs": true, "debugfs": true, "tracefs": true, "hugetlbfs": true,
			"mqueue": true, "fusectl": true, "configfs": true, "ramfs": true,
			"binfmt_misc": true, "autofs": true, "overlay": true,
		}

		if skipFstypes[fstype] {
			continue
		}

		// Only map directories that look like book/media paths
		// Skip system directories
		if strings.HasPrefix(containerPath, "/usr") ||
			strings.HasPrefix(containerPath, "/bin") ||
			strings.HasPrefix(containerPath, "/sbin") ||
			strings.HasPrefix(containerPath, "/lib") ||
			strings.HasPrefix(containerPath, "/etc") ||
			strings.HasPrefix(containerPath, "/var") ||
			strings.HasPrefix(containerPath, "/sys") ||
			strings.HasPrefix(containerPath, "/dev") ||
			strings.HasPrefix(containerPath, "/run") ||
			strings.HasPrefix(containerPath, "/boot") ||
			strings.HasPrefix(containerPath, "/root") ||
			strings.HasPrefix(containerPath, "/home") ||
			containerPath == "/" {
			continue
		}

		mappings[hostPath] = containerPath
	}

	return mappings
}

func cbzContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func naturalCompare(a, b string) int {
	a = strings.ToLower(a)
	b = strings.ToLower(b)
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

func getCbzManifest(filePath string) (*cbzManifest, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}

	size := info.Size()
	modTime := info.ModTime().UnixNano()

	cbzManifestCache.RLock()
	cached := cbzManifestCache.items[filePath]
	if cached != nil && cached.size == size && cached.modTime == modTime {
		cbzManifestCache.RUnlock()
		return cached, nil
	}
	cbzManifestCache.RUnlock()

	reader, err := zip.OpenReader(filePath)
	if err != nil {
		if comicarchive.SniffFormat(filePath) == "rar" {
			return getCbrManifest(filePath)
		}
		return nil, err
	}
	defer reader.Close()

	entries := make([]cbzManifestEntry, 0, len(reader.File))
	for _, f := range reader.File {
		if f.FileInfo().IsDir() || strings.Contains(f.Name, "__MACOSX/") {
			continue
		}
		contentType := cbzContentType(filepath.Ext(f.Name))
		if contentType == "" {
			continue
		}
		entries = append(entries, cbzManifestEntry{
			Name:             f.Name,
			ContentType:      contentType,
			UncompressedSize: f.UncompressedSize64,
			CRC32:            f.CRC32,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return naturalCompare(entries[i].Name, entries[j].Name) < 0
	})

	manifest := &cbzManifest{
		size:    size,
		modTime: modTime,
		entries: entries,
	}
	cbzManifestCache.Lock()
	if len(cbzManifestCache.items) >= maxComicManifestCacheEntries {
		for k := range cbzManifestCache.items {
			delete(cbzManifestCache.items, k)
			if len(cbzManifestCache.items) < maxComicManifestCacheEntries {
				break
			}
		}
	}
	cbzManifestCache.items[filePath] = manifest
	cbzManifestCache.Unlock()

	return manifest, nil
}

// countCbzPages returns the number of image pages in a CBZ archive.
func countCbzPages(filePath string) (int, error) {
	manifest, err := getCbzManifest(filePath)
	if err != nil {
		return 0, err
	}
	return len(manifest.entries), nil
}

func countCbrPages(filePath string) (int, error) {
	manifest, err := getCbrManifest(filePath)
	if err != nil {
		return 0, err
	}
	return len(manifest.entries), nil
}

func countCbxPages(filePath, format string) (int, error) {
	switch strings.ToLower(format) {
	case "cbz":
		return countCbzPages(filePath)
	case "cbr", "cb7", "cbt":
		return countCbrPages(filePath)
	default:
		return 0, fmt.Errorf("unsupported comic archive format %q", format)
	}
}

func countPdfPages(filePath string) (int, error) {
	if meta, err := mediatool.PdfMeta(context.Background(), filePath); err == nil && meta != nil && meta.PageCount > 0 {
		return meta.PageCount, nil
	}
	if pdfinfoPath, err := exec.LookPath("pdfinfo"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, runErr := exec.CommandContext(ctx, pdfinfoPath, filePath).Output()
		if runErr == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.HasPrefix(line, "Pages:") {
					if n, parseErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pages:"))); parseErr == nil && n > 0 {
						return n, nil
					}
				}
			}
		}
	}
	return 0, fmt.Errorf("failed to count PDF pages for %s", filepath.Base(filePath))
}

func selectBookFileByFormat(bookID int64, preferredFormat string) (string, string, error) {
	rows, err := appDB.Query(`
		SELECT path, format
		FROM book_file
		WHERE book_id = ? AND missing_at IS NULL
		ORDER BY id
	`, bookID)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()

	preferredFormat = strings.ToLower(strings.TrimSpace(preferredFormat))
	var fallbackPath, fallbackFormat string

	for rows.Next() {
		var filePath, format string
		if err := rows.Scan(&filePath, &format); err != nil {
			continue
		}
		if fallbackPath == "" {
			fallbackPath = filePath
			fallbackFormat = format
		}
		if preferredFormat != "" && strings.EqualFold(format, preferredFormat) {
			return filePath, format, nil
		}
	}

	if err := rows.Err(); err != nil {
		return "", "", err
	}
	if fallbackPath == "" {
		return "", "", sql.ErrNoRows
	}

	return fallbackPath, fallbackFormat, nil
}

// selectBookFileForRequest prefers an exact active file_id. The format fallback
// remains for old links, while new readers cannot drift between duplicate files.
func selectBookFileForRequest(r *http.Request, bookID int64, preferredFormat string) (string, string, error) {
	fileIDValue := strings.TrimSpace(r.URL.Query().Get("file_id"))
	if fileIDValue == "" {
		return selectBookFileByFormat(bookID, preferredFormat)
	}
	fileID, err := strconv.ParseInt(fileIDValue, 10, 64)
	if err != nil || fileID <= 0 {
		return "", "", sql.ErrNoRows
	}
	var filePath, format string
	err = appDB.QueryRow(`
		SELECT path, format
		FROM book_file
		WHERE id = ? AND book_id = ? AND missing_at IS NULL
	`, fileID, bookID).Scan(&filePath, &format)
	return filePath, format, err
}

// ServeBookFileHandler serves the raw book file for download
func ServeBookFileHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	// Translate host path to container path if needed
	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	// Set content type based on format
	contentTypes := map[string]string{
		"epub": "application/epub+zip",
		"pdf":  "application/pdf",
		"cbz":  "application/vnd.comicbook+zip",
		"cbr":  "application/vnd.comicbook-rar",
		"mp3":  "audio/mpeg",
		"m4a":  "audio/mp4",
		"m4b":  "audio/mp4",
		"flac": "audio/flac",
		"ogg":  "audio/ogg",
		"wav":  "audio/wav",
	}

	if contentType, ok := contentTypes[format]; ok {
		w.Header().Set("Content-Type", contentType)
	}

	w.Header().Set("Content-Disposition", formatContentDisposition("inline", filePath))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", fmt.Sprintf("\"bookfile-%d-%d-%d\"", bookIDInt, info.Size(), info.ModTime().Unix()))
	serveFileWithRange(w, r, filePath)
}

func serveBookFileByID(w http.ResponseWriter, r *http.Request, disposition string) {
	bookID := chi.URLParam(r, "bookID")
	fileID := chi.URLParam(r, "fileID")
	current := getUserFromContext(r.Context())

	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	fileIDInt, err := strconv.ParseInt(fileID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid file ID")
		return
	}

	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	if !requirePermission(current, PermissionDownloadBooks) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var filePath, format string
	err = appDB.QueryRow(`
		SELECT path, format
		FROM book_file
		WHERE id = ? AND book_id = ? AND missing_at IS NULL
	`, fileIDInt, bookIDInt).Scan(&filePath, &format)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	w.Header().Set("Content-Disposition", formatContentDisposition(disposition, filePath))

	serveFileWithRange(w, r, filePath)
}

func ServeBookFileByIDHandler(w http.ResponseWriter, r *http.Request) {
	serveBookFileByID(w, r, "attachment")
}

func ConvertBookFileHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	fileID := chi.URLParam(r, "fileID")
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	current := getUserFromContext(r.Context())

	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	fileIDInt, err := strconv.ParseInt(fileID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid file ID")
		return
	}

	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	if !requirePermission(current, PermissionDownloadBooks) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	switch format {
	case "epub", "fb2", "txt", "rtf":
	default:
		errorResponse(w, http.StatusBadRequest, "Unsupported conversion format")
		return
	}

	var filePath, sourceFormat string
	err = appDB.QueryRow(`
		SELECT path, format
		FROM book_file
		WHERE id = ? AND book_id = ? AND missing_at IS NULL
	`, fileIDInt, bookIDInt).Scan(&filePath, &sourceFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	sourceFormat = strings.ToLower(sourceFormat)
	if !isSupportedTextBookFormat(sourceFormat) && sourceFormat != "pdf" {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf("Format '%s' cannot be converted to %s", sourceFormat, format))
		return
	}

	if sourceFormat == format {
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", replaceFileExt(filepath.Base(filePath), format)))
		http.ServeFile(w, r, filePath)
		return
	}

	tempDir := filepath.Join(appConfig.GetBookCachePath(), "downloads")
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to prepare conversion")
		return
	}

	tempFile, err := os.CreateTemp(tempDir, fmt.Sprintf("book-%d-*."+format, bookIDInt))
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to create conversion output")
		return
	}
	tempFilePath := tempFile.Name()
	tempFile.Close()
	defer os.Remove(tempFilePath)

	if err := convertEbookContext(r.Context(), filePath, tempFilePath); err != nil {
		log.Printf("Book conversion failed for book=%d file=%d: %v\n", bookIDInt, fileIDInt, err)
		errorResponse(w, http.StatusInternalServerError, "Failed to convert book file")
		return
	}

	downloadName := replaceFileExt(filepath.Base(filePath), format)
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", downloadName))
	switch format {
	case "epub":
		w.Header().Set("Content-Type", "application/epub+zip")
	case "fb2":
		w.Header().Set("Content-Type", "application/fb2+xml")
	case "txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case "rtf":
		w.Header().Set("Content-Type", "application/rtf")
	}
	http.ServeFile(w, r, tempFilePath)
}

func replaceFileExt(name, ext string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + "." + ext
}

// ServeEpubResourceHandler serves individual resources from an EPUB file
func ServeEpubResourceHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	resourcePath := chi.URLParam(r, "*")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var filePath string
	if strings.TrimSpace(r.URL.Query().Get("file_id")) != "" {
		selectedPath, selectedFormat, selectErr := selectBookFileForRequest(r, bookIDInt, "epub")
		if selectErr == nil && strings.EqualFold(selectedFormat, "epub") {
			filePath = selectedPath
		}
	}
	if filePath == "" {
		err = appDB.QueryRow(`
			SELECT path FROM book_file WHERE book_id = ? AND format = 'epub' AND missing_at IS NULL ORDER BY id LIMIT 1
		`, bookID).Scan(&filePath)
	}

	if err != nil {
		errorResponse(w, http.StatusNotFound, "EPUB file not found")
		return
	}

	// Translate host path to container path if needed
	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}

	// Open the EPUB as a ZIP file
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to open EPUB")
		return
	}
	defer reader.Close()

	// Find and serve the resource
	for _, f := range reader.File {
		// Normalize paths for comparison
		f.Name = strings.TrimPrefix(f.Name, "./")
		resourcePath = strings.TrimPrefix(resourcePath, "./")

		if f.Name == resourcePath {
			rc, err := f.Open()
			if err != nil {
				errorResponse(w, http.StatusInternalServerError, "Failed to open resource")
				return
			}
			defer rc.Close()

			// EPUB content is untrusted book data. Prevent script execution in the app origin.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; media-src 'self'; script-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")

			// Set content type based on extension
			ext := strings.ToLower(filepath.Ext(resourcePath))
			contentTypes := map[string]string{
				".html":  "text/html",
				".xhtml": "application/xhtml+xml",
				".css":   "text/css",
				".js":    "application/octet-stream",
				".jpg":   "image/jpeg",
				".jpeg":  "image/jpeg",
				".png":   "image/png",
				".gif":   "image/gif",
				".svg":   "image/svg+xml",
				".ncx":   "application/x-dtbncx+xml",
				".opf":   "application/oebps-package+xml",
			}

			if contentType, ok := contentTypes[ext]; ok {
				w.Header().Set("Content-Type", contentType)
			} else {
				w.Header().Set("Content-Type", "application/octet-stream")
			}

			io.Copy(w, rc)
			return
		}
	}

	errorResponse(w, http.StatusNotFound, "Resource not found")
}

// ServeCbxPageHandler serves individual pages from a CBX archive
func ServeCbxPageHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	pageNumStr := chi.URLParam(r, "pageNum")
	requestedFormat := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	pageNum, err := strconv.Atoi(pageNumStr)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid page number")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil || (requestedFormat == "" && format != "cbz" && format != "cbr" && format != "cb7" && format != "cbt") {
		err = appDB.QueryRow(`
			SELECT path, format FROM book_file
			WHERE book_id = ? AND missing_at IS NULL AND format IN ('cbz', 'cbr', 'cb7', 'cbt')
			ORDER BY id
			LIMIT 1
		`, bookIDInt).Scan(&filePath, &format)
	}
	if err != nil {
		errorResponse(w, http.StatusNotFound, "CBX file not found")
		return
	}
	if format != "cbz" && format != "cbr" && format != "cb7" && format != "cbt" {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf("Format '%s' is not supported for comic reading.", format))
		return
	}

	// Translate host path to container path if needed
	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}

	switch format {
	case "cbz":
		serveCbzPage(w, r, filePath, pageNum)
	case "cbr", "cb7", "cbt":
		serveCbrPageWithRequest(w, r, filePath, pageNum)
	default:
		errorResponse(w, http.StatusNotImplemented, "Format not supported")
	}
}

func serveCbzPage(w http.ResponseWriter, r *http.Request, filePath string, pageNum int) {
	manifest, err := getCbzManifest(filePath)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to open CBZ")
		return
	}
	if pageNum < 1 || pageNum > len(manifest.entries) {
		errorResponse(w, http.StatusNotFound, "Page not found")
		return
	}

	entry := manifest.entries[pageNum-1]
	etag := fmt.Sprintf("\"cbz-%d-%d-%d-%08x\"", manifest.size, manifest.modTime, pageNum, entry.CRC32)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	reader, err := zip.OpenReader(filePath)
	if err != nil {
		if comicarchive.SniffFormat(filePath) == "rar" {
			serveCbrPageWithRequest(w, r, filePath, pageNum)
			return
		}
		errorResponse(w, http.StatusInternalServerError, "Failed to open CBZ")
		return
	}
	defer reader.Close()

	var pageFile *zip.File
	for _, f := range reader.File {
		if f.Name == entry.Name {
			pageFile = f
			break
		}
	}

	if pageFile == nil {
		errorResponse(w, http.StatusNotFound, "Page not found")
		return
	}

	rc, err := pageFile.Open()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to open page")
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", entry.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", etag)
	if entry.UncompressedSize > 0 {
		w.Header().Set("Content-Length", strconv.FormatUint(entry.UncompressedSize, 10))
	}
	_, _ = io.Copy(w, rc)
}

func cbrArchiveCommands() []archiveCommand {
	return cbrArchiveCommandsForFile("")
}

func cbrArchiveCommandsForFile(filePath string) []archiveCommand {
	unrarCmd := archiveCommand{
		name: "unrar",
		args: func(filePath string, entryName string) []string {
			if entryName == "" {
				return []string{"lb", "-c-", "--", filePath}
			}
			return []string{"p", "-inul", "-c-", "--", filePath, entryName}
		},
	}
	sevenZipCmd := archiveCommand{
		name: "7z",
		args: func(filePath string, entryName string) []string {
			if entryName == "" {
				return []string{"l", "-slt", "--", filePath}
			}
			return []string{"x", "-so", "--", filePath, entryName}
		},
	}
	bsdtarCmd := archiveCommand{
		name: "bsdtar",
		args: func(filePath string, entryName string) []string {
			if entryName == "" {
				return []string{"-tf", filePath}
			}
			return []string{"-xOf", filePath, "--", entryName}
		},
	}

	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".cb7", ".7z":
		return []archiveCommand{sevenZipCmd, bsdtarCmd}
	case ".cbt", ".tar":
		return []archiveCommand{bsdtarCmd, sevenZipCmd}
	default:
		return []archiveCommand{unrarCmd, bsdtarCmd, sevenZipCmd}
	}
}

func parseCbrListOutput(toolName, output string) []cbzManifestEntry {
	var entries []cbzManifestEntry
	switch toolName {
	case "7z":
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "Path = ") {
				continue
			}
			name := strings.TrimSpace(strings.TrimPrefix(line, "Path = "))
			if name == "" || name == "." || strings.HasSuffix(name, "/") || strings.HasSuffix(name, "\\") || strings.Contains(name, "__MACOSX/") {
				continue
			}
			contentType := cbzContentType(filepath.Ext(name))
			if contentType == "" {
				continue
			}
			entries = append(entries, cbzManifestEntry{Name: name, ContentType: contentType})
		}
	default:
		for _, line := range strings.Split(output, "\n") {
			name := strings.TrimSpace(line)
			if name == "" || strings.HasSuffix(name, "/") || strings.HasSuffix(name, "\\") || strings.Contains(name, "__MACOSX/") {
				continue
			}
			contentType := cbzContentType(filepath.Ext(name))
			if contentType == "" {
				continue
			}
			entries = append(entries, cbzManifestEntry{Name: name, ContentType: contentType})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return naturalCompare(entries[i].Name, entries[j].Name) < 0
	})
	return entries
}

func getCbrManifest(filePath string) (*cbzManifest, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	size := info.Size()
	modTime := info.ModTime().Unix()

	cbrManifestCache.RLock()
	cached := cbrManifestCache.items[filePath]
	cbrManifestCache.RUnlock()
	if cached != nil && cached.size == size && cached.modTime == modTime {
		return cached, nil
	}

	sniffed := comicarchive.SniffFormat(filePath)
	if sniffed == "zip" {
		if zipEntries, zipErr := comicarchive.ListZIP(filePath); zipErr == nil && len(zipEntries) > 0 {
			if manifest := buildManifestFromComicEntries(size, modTime, zipEntries); manifest != nil {
				cacheCbrManifest(filePath, manifest)
				return manifest, nil
			}
		}
	}
	if sniffed == "rar" || strings.EqualFold(filepath.Ext(filePath), ".cbr") {
		if rarEntries, rarErr := comicarchive.ListRAR(filePath); rarErr == nil && len(rarEntries) > 0 {
			if manifest := buildManifestFromComicEntries(size, modTime, rarEntries); manifest != nil {
				cacheCbrManifest(filePath, manifest)
				return manifest, nil
			}
		}
	}

	if isBloodNativeComicArchive(filePath) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var listed *mediatool.ArchiveListResult
		listErr := mediatool.DefaultImagePool().Do(ctx, func(poolCtx context.Context) error {
			var err error
			listed, err = mediatool.ArchiveList(poolCtx, filePath)
			return err
		})
		cancel()
		if listErr == nil && listed != nil && len(listed.Entries) > 0 {
			entries := make([]cbzManifestEntry, 0, len(listed.Entries))
			for _, name := range listed.Entries {
				contentType := cbzContentType(filepath.Ext(name))
				if contentType == "" {
					continue
				}
				entries = append(entries, cbzManifestEntry{Name: name, ContentType: contentType})
			}
			if len(entries) > 0 {
				sort.Slice(entries, func(i, j int) bool {
					return naturalCompare(entries[i].Name, entries[j].Name) < 0
				})
				manifest := &cbzManifest{size: size, modTime: modTime, entries: entries}
				cacheCbrManifest(filePath, manifest)
				return manifest, nil
			}
		}
	}

	var lastErr error
	for _, command := range cbrArchiveCommandsForFile(filePath) {
		if _, err := exec.LookPath(command.name); err != nil {
			lastErr = err
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		output, err := exec.CommandContext(ctx, command.name, command.args(filePath, "")...).CombinedOutput()
		cancel()
		if err != nil {
			lastErr = fmt.Errorf("%s failed to list CBR archive: %w: %s", command.name, err, strings.TrimSpace(string(output)))
			continue
		}

		entries := parseCbrListOutput(command.name, string(output))
		if len(entries) == 0 {
			lastErr = fmt.Errorf("%s found no image pages in CBR archive", command.name)
			continue
		}

		manifest := &cbzManifest{size: size, modTime: modTime, entries: entries}
		cacheCbrManifest(filePath, manifest)
		return manifest, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no supported CBR extraction tool found; install unrar, 7z, or bsdtar")
	}
	return nil, lastErr
}

func buildManifestFromComicEntries(size, modTime int64, rawEntries []comicarchive.Entry) *cbzManifest {
	entries := make([]cbzManifestEntry, 0, len(rawEntries))
	for _, entry := range rawEntries {
		name := entry.Name
		if name == "" || strings.HasSuffix(name, "/") || strings.HasSuffix(name, "\\") ||
			strings.Contains(name, "__MACOSX/") || strings.Contains(name, "__MACOSX\\") {
			continue
		}
		base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
		if strings.HasPrefix(base, ".") {
			continue
		}
		contentType := cbzContentType(filepath.Ext(name))
		if contentType == "" {
			continue
		}
		entries = append(entries, cbzManifestEntry{Name: name, ContentType: contentType})
	}
	if len(entries) == 0 {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return naturalCompare(entries[i].Name, entries[j].Name) < 0
	})
	return &cbzManifest{size: size, modTime: modTime, entries: entries}
}

func isBloodNativeComicArchive(filePath string) bool {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".cbt", ".tar", ".cb7", ".7z":
		return true
	default:
		return false
	}
}

func cacheCbrManifest(filePath string, manifest *cbzManifest) {
	cbrManifestCache.Lock()
	if len(cbrManifestCache.items) >= maxComicManifestCacheEntries {
		for k := range cbrManifestCache.items {
			delete(cbrManifestCache.items, k)
			if len(cbrManifestCache.items) < maxComicManifestCacheEntries {
				break
			}
		}
	}
	cbrManifestCache.items[filePath] = manifest
	cbrManifestCache.Unlock()
}

func extractComicPageWithMediaTool(parentCtx context.Context, filePath, entryName string) ([]byte, error) {
	tmpFile, err := os.CreateTemp("", "cryptorum-comic-page-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(parentCtx, 60*time.Second)
	defer cancel()

	err = mediatool.DefaultImagePool().Do(ctx, func(poolCtx context.Context) error {
		return mediatool.ArchiveExtract(poolCtx, filePath, entryName, tmpPath)
	})
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 || info.Size() > maxCbrPageBytes {
		return nil, fmt.Errorf("extracted page size %d out of bounds", info.Size())
	}
	return os.ReadFile(tmpPath)
}

func serveCbrPage(w http.ResponseWriter, filePath string, pageNum int) {
	serveCbrPageWithRequest(w, nil, filePath, pageNum)
}

func serveCbrPageWithRequest(w http.ResponseWriter, r *http.Request, filePath string, pageNum int) {
	manifest, err := getCbrManifest(filePath)
	if err != nil {
		log.Printf("Failed to open CBR %s: %v\n", filePath, err)
		errorResponse(w, http.StatusInternalServerError, "Failed to open CBR")
		return
	}
	if pageNum < 1 || pageNum > len(manifest.entries) {
		errorResponse(w, http.StatusNotFound, "Page not found")
		return
	}

	entry := manifest.entries[pageNum-1]
	etag := fmt.Sprintf("\"cbr-%d-%d-%d\"", manifest.size, manifest.modTime, pageNum)
	if r != nil && r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	parentCtx := context.Background()
	if r != nil {
		parentCtx = r.Context()
	}

	sniffed := comicarchive.SniffFormat(filePath)
	if sniffed == "zip" {
		if data, extractErr := comicarchive.ReadZIPEntry(filePath, entry.Name, maxCbrPageBytes); extractErr == nil && len(data) > 0 {
			w.Header().Set("Content-Type", entry.ContentType)
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
	}
	if sniffed == "rar" || strings.EqualFold(filepath.Ext(filePath), ".cbr") {
		if data, extractErr := comicarchive.ReadRAREntry(filePath, entry.Name, maxCbrPageBytes); extractErr == nil && len(data) > 0 {
			w.Header().Set("Content-Type", entry.ContentType)
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
	}

	if isBloodNativeComicArchive(filePath) {
		if data, extractErr := extractComicPageWithMediaTool(parentCtx, filePath, entry.Name); extractErr == nil && len(data) > 0 && len(data) <= maxCbrPageBytes {
			w.Header().Set("Content-Type", entry.ContentType)
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
	}

	var lastErr error
	for _, command := range cbrArchiveCommandsForFile(filePath) {
		if _, err := exec.LookPath(command.name); err != nil {
			lastErr = err
			continue
		}

		ctx, cancel := context.WithTimeout(parentCtx, 60*time.Second)
		cmd := exec.CommandContext(ctx, command.name, command.args(filePath, entry.Name)...)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			cancel()
			lastErr = err
			continue
		}

		var buf bytes.Buffer
		_, copyErr := io.Copy(&buf, io.LimitReader(stdout, maxCbrPageBytes+1))
		waitErr := cmd.Wait()
		cancel()
		if copyErr != nil {
			lastErr = copyErr
			continue
		}
		if buf.Len() > maxCbrPageBytes {
			lastErr = fmt.Errorf("%s extracted page exceeded size limit", command.name)
			continue
		}
		if waitErr != nil {
			lastErr = fmt.Errorf("%s failed to extract CBR page: %w: %s", command.name, waitErr, strings.TrimSpace(stderr.String()))
			continue
		}
		if buf.Len() == 0 {
			lastErr = fmt.Errorf("%s produced empty output for CBR page", command.name)
			continue
		}

		w.Header().Set("Content-Type", entry.ContentType)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		_, _ = w.Write(buf.Bytes())
		return
	}

	log.Printf("Failed to extract CBR page %d from %s: %v\n", pageNum, filePath, lastErr)
	errorResponse(w, http.StatusInternalServerError, "Failed to extract CBR page")
}

// ServeCoverHandler serves book covers
func ServeCoverHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	coverPath, coverUpdatedOn, err := resolveCoverFile(bookID)
	if err != nil || coverPath == "" {
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to resolve cover")
		} else {
			errorResponse(w, http.StatusNotFound, "Cover not found")
		}
		return
	}
	serveCoverFile(w, r, bookID, coverPath, coverUpdatedOn)
}

// ServeCoverThumbHandler serves book cover thumbnails
func ServeCoverThumbHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	sizeName := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("size")))
	if _, ok := coverThumbSizes[sizeName]; !ok {
		sizeName = "medium"
	}

	coverPath, coverUpdatedOn, err := resolveCoverFile(bookID)
	if err != nil || coverPath == "" {
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to resolve cover")
		} else {
			errorResponse(w, http.StatusNotFound, "Cover not found")
		}
		return
	}

	thumbDir := appConfig.GetThumbsPath()
	thumbPath := filepath.Join(thumbDir, fmt.Sprintf("%s-%s.jpg", bookID, sizeName))
	requestVersion := strings.TrimSpace(r.URL.Query().Get("v"))
	versionMatches := requestVersion != "" && requestVersion == strconv.FormatInt(coverUpdatedOn, 10)

	if info, statErr := os.Stat(thumbPath); statErr == nil && !info.IsDir() && info.ModTime().Unix() >= coverUpdatedOn {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("ETag", fmt.Sprintf("\"cover-thumb-%s-%s-%d\"", bookID, sizeName, coverUpdatedOn))
		w.Header().Set("Last-Modified", time.Unix(coverUpdatedOn, 0).UTC().Format(http.TimeFormat))
		if versionMatches {
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
		}
		http.ServeFile(w, r, thumbPath)
		return
	}

	if err := generateCoverThumb(r.Context(), coverPath, thumbPath, sizeName); err != nil {
		if r.Context().Err() != nil {
			return
		}
		log.Printf("Failed to generate cover thumb for book %s (%s): %v", bookID, sizeName, err)
		serveCoverFile(w, r, bookID, coverPath, coverUpdatedOn)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", fmt.Sprintf("\"cover-thumb-%s-%s-%d\"", bookID, sizeName, coverUpdatedOn))
	w.Header().Set("Last-Modified", time.Unix(coverUpdatedOn, 0).UTC().Format(http.TimeFormat))
	if versionMatches {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	}
	http.ServeFile(w, r, thumbPath)
}

// TocItem represents a table of contents entry
type TocItem struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Level    int       `json:"level"`
	Children []TocItem `json:"children,omitempty"`
}

// ServeContinuousBookHandler serves cached HTML derived from the canonical
// processed text-book package for continuous scrolling reading.
func ServeContinuousBookHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	if !isSupportedTextBookFormat(format) {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf(
			"Format '%s' is not supported for continuous reading.", format,
		))
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}

	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		errorResponse(w, http.StatusNotFound, "Book file not found at path: "+filePath)
		return
	}

	log.Printf("Serving continuous content for book %s at path: %s\n", bookID, filePath)

	htmlContent, err := getOrConvertBook(bookID, filePath, format)
	if err != nil {
		log.Printf("Conversion error for book %s: %v\n", bookID, err)
		errorResponse(w, http.StatusInternalServerError, "Failed to convert book: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write([]byte(appendContinuousFileID(htmlContent, bookID, r.URL.Query().Get("file_id"))))
}

func appendContinuousFileID(content, bookID, fileID string) string {
	if strings.TrimSpace(fileID) == "" {
		return content
	}
	if parsed, err := strconv.ParseInt(fileID, 10, 64); err != nil || parsed <= 0 {
		return content
	}
	prefix := regexp.QuoteMeta("/api/books/" + bookID + "/continuous/media/")
	assetURL := regexp.MustCompile(prefix + `[^"'\s)]+`)
	return assetURL.ReplaceAllStringFunc(content, func(value string) string {
		base, frag, hasFrag := strings.Cut(value, "#")
		if strings.Contains(base, "?") {
			base = base + "&file_id=" + fileID
		} else {
			base = base + "?file_id=" + fileID
		}
		if hasFrag {
			return base + "#" + frag
		}
		return base
	})
}

// getOrConvertBook returns cached HTML or builds the canonical processed package.
func getOrConvertBook(bookID, filePath, format string) (string, error) {
	result, err := ensureProcessedTextBook(bookID, filePath, format)
	if err != nil {
		return "", err
	}

	return result.HTMLContent, nil
}

// ServeContinuousMediaHandler serves media files (images) extracted from converted books
func ServeContinuousMediaHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	mediaPath := chi.URLParam(r, "*")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}
	if !isSupportedTextBookFormat(format) {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf(
			"Format '%s' is not supported for continuous reading.", format,
		))
		return
	}
	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		errorResponse(w, http.StatusNotFound, "Book file not found at path: "+filePath)
		return
	}
	if _, err := ensureProcessedTextBook(bookID, filePath, format); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to process book: "+err.Error())
		return
	}

	paths := getTextBookCachePaths(bookID, format, filePath)
	explodedPath := filepath.Join(paths.ExplodedDir, filepath.FromSlash(mediaPath))

	// Security: prevent path traversal
	cleanCacheDir := filepath.Clean(paths.ExplodedDir)
	cleanFilePath := filepath.Clean(explodedPath)
	if !strings.HasPrefix(cleanFilePath, cleanCacheDir+string(filepath.Separator)) {
		errorResponse(w, http.StatusForbidden, "Invalid media path")
		return
	}

	info, err := os.Stat(cleanFilePath)
	if err != nil || info.IsDir() {
		errorResponse(w, http.StatusNotFound, "Media file not found")
		return
	}

	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data: blob:; style-src 'none'; script-src 'none'; object-src 'none'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, cleanFilePath)
}

// ServeContinuousTocHandler returns the table of contents for a book's continuous view
func ServeContinuousTocHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}

	var toc []TocItem

	if isSupportedTextBookFormat(format) {
		// Ensure book is converted (TOC is parsed from NCX)
		if _, err := ensureProcessedTextBook(bookID, filePath, format); err != nil {
			log.Printf("Failed to convert book %s for TOC: %v\n", bookID, err)
			toc = []TocItem{}
		} else {
			tocCachePath := getTextBookCachePaths(bookID, format, filePath).TocCachePath
			if data, err := os.ReadFile(tocCachePath); err == nil {
				json.Unmarshal(data, &toc)
			} else {
				log.Printf("Failed to read cached TOC: %v\n", err)
				toc = []TocItem{}
			}
		}
	} else {
		toc = []TocItem{}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(toc); err != nil {
		log.Printf("Failed to encode TOC: %v\n", err)
	}
}

// extractTocFromHTML extracts a table of contents from pandoc-generated HTML headings
func extractTocFromHTML(htmlContent string) []TocItem {
	re := regexp.MustCompile(`(?s)<h([1-3])([^>]*)>(.*?)</h[1-3]>`)
	idRe := regexp.MustCompile(`\bid="([^"]*)"`)

	var flat []TocItem
	matches := re.FindAllStringSubmatch(htmlContent, -1)

	for _, m := range matches {
		level, _ := strconv.Atoi(m[1])
		attrs := m[2]
		content := m[3]

		label := stripHTMLTags(strings.TrimSpace(content))
		if label == "" {
			continue
		}

		var id string
		if idMatch := idRe.FindStringSubmatch(attrs); len(idMatch) > 1 {
			id = idMatch[1]
		}

		flat = append(flat, TocItem{
			ID:    id,
			Label: label,
			Level: level,
		})
	}

	return buildTocHierarchy(flat)
}

// buildTocHierarchy converts a flat list of TOC items into a nested tree
func buildTocHierarchy(flat []TocItem) []TocItem {
	if len(flat) == 0 {
		return []TocItem{}
	}

	// Simple approach: use a stack to build hierarchy
	var roots []TocItem
	// Stack of pointers into the result slice - track last item at each level
	type stackEntry struct {
		item  *TocItem
		level int
	}
	var stack []stackEntry

	for _, item := range flat {
		item := item // copy
		item.Children = nil

		// Pop stack items at same or deeper level
		for len(stack) > 0 && stack[len(stack)-1].level >= item.Level {
			stack = stack[:len(stack)-1]
		}

		if len(stack) == 0 {
			roots = append(roots, item)
			stack = append(stack, stackEntry{&roots[len(roots)-1], item.Level})
		} else {
			parent := stack[len(stack)-1].item
			parent.Children = append(parent.Children, item)
			stack = append(stack, stackEntry{&parent.Children[len(parent.Children)-1], item.Level})
		}
	}

	return roots
}

// ServeContinuousStylesHandler serves the preserved stylesheet.css for original layout
func ServeContinuousStylesHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}
	if !isSupportedTextBookFormat(format) {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf(
			"Format '%s' is not supported for continuous reading.", format,
		))
		return
	}
	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	if _, err := ensureProcessedTextBook(bookID, filePath, format); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to process book: "+err.Error())
		return
	}
	cssPath := getTextBookCachePaths(bookID, format, filePath).CSSCachePath
	if _, err := os.Stat(cssPath); os.IsNotExist(err) {
		w.Header().Set("Content-Type", "text/css")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("/* No preserved styles available */"))
		return
	}

	w.Header().Set("Content-Type", "text/css")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data: blob:; font-src 'self' data:; script-src 'none'; object-src 'none'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	css, err := os.ReadFile(cssPath)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to read preserved styles")
		return
	}
	w.Write([]byte(appendContinuousFileID(string(css), bookID, r.URL.Query().Get("file_id"))))
}

// ServeProcessedBookFileHandler serves the canonical processed EPUB for text readers.
func ServeProcessedBookFileHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	requestedFormat := r.URL.Query().Get("format")
	current := getUserFromContext(r.Context())
	bookIDInt, err := strconv.ParseInt(bookID, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid book ID")
		return
	}
	allowed, err := canAccessBook(current, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	if !isSupportedTextBookFormat(format) {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf(
			"Format '%s' is not supported for processed ebook reading.", format,
		))
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	result, err := ensureProcessedTextBook(bookID, filePath, format)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to process book: "+err.Error())
		return
	}

	if result.EPUBPath == "" {
		errorResponse(w, http.StatusNotFound, "Processed EPUB is unavailable for this book")
		return
	}
	w.Header().Set("Content-Type", "application/epub+zip")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Disposition", formatContentDisposition("inline", fmt.Sprintf("%s-processed.epub", bookID)))
	http.ServeFile(w, r, result.EPUBPath)
}
