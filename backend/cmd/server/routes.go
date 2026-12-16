package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"cryptorum/internal/auth"
	"cryptorum/internal/config"
	"cryptorum/internal/coverprefs"
	"cryptorum/internal/db"
	"cryptorum/internal/folderbrowse"
	"cryptorum/internal/metaprotection"
	"cryptorum/internal/scanner"
	"cryptorum/internal/seriesnum"
)

type filterList []string

const (
	loginRequestBodyLimit = 16 << 10
	loginAttemptWindow    = 5 * time.Minute
	loginBlockDuration    = 5 * time.Minute
	loginMaxFailures      = 8
)

type loginThrottleEntry struct {
	failures     int
	firstFailure time.Time
	blockedUntil time.Time
}

var loginThrottle = struct {
	sync.Mutex
	entries map[string]loginThrottleEntry
}{
	entries: make(map[string]loginThrottleEntry),
}

func (f *filterList) UnmarshalJSON(data []byte) error {
	if strings.TrimSpace(string(data)) == "null" {
		*f = nil
		return nil
	}

	var values []string
	if err := json.Unmarshal(data, &values); err == nil {
		*f = cleanFilterValues(values, false)
		return nil
	}

	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*f = cleanFilterValues([]string{value}, false)
	return nil
}

type bulkFilterRequest struct {
	LibraryID       string     `json:"library_id"`
	Author          filterList `json:"author"`
	Series          filterList `json:"series"`
	Genre           filterList `json:"genre"`
	Tags            filterList `json:"tags"`
	Format          filterList `json:"format"`
	Publisher       filterList `json:"publisher"`
	Language        filterList `json:"language"`
	Status          filterList `json:"status"`
	Query           string     `json:"q"`
	FilterMode      string     `json:"filter_mode"`
	ValueFilterMode string     `json:"value_filter_mode"`
}

func cleanFilterValues(values []string, splitComma bool) []string {
	var cleaned []string
	seen := make(map[string]bool)
	for _, raw := range values {
		parts := []string{raw}
		if splitComma {
			parts = strings.Split(raw, ",")
		}
		for _, part := range parts {
			value := strings.TrimSpace(part)
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			cleaned = append(cleaned, value)
		}
	}
	return cleaned
}

func addHierarchicalJSONFilterCondition(
	addFilterCondition func(string, ...interface{}),
	column string,
	value string,
) {
	addFilterCondition(hierarchicalJSONFilterCondition(column), hierarchicalJSONFilterArgs(value)...)
}

func addTagOrGenreFilterCondition(addFilterCondition func(string, ...interface{}), value string) {
	tagCondition := hierarchicalJSONFilterCondition("bm.tags")
	genreCondition := hierarchicalJSONFilterCondition("bm.genres")
	args := append(hierarchicalJSONFilterArgs(value), hierarchicalJSONFilterArgs(value)...)
	addFilterCondition("("+tagCondition+" OR "+genreCondition+")", args...)
}

func hierarchicalJSONFilterCondition(column string) string {
	return fmt.Sprintf(
		`EXISTS (SELECT 1 FROM json_each(COALESCE(%s, '[]')) WHERE value = ? OR value LIKE ? OR value LIKE ? OR value LIKE ?)`,
		column,
	)
}

func hierarchicalJSONFilterArgs(value string) []interface{} {
	return []interface{}{
		value,
		value + ".%",
		"%." + value,
		"%." + value + ".%",
	}
}

type sqlFilterGroup struct {
	condition string
	args      []interface{}
}

func normalizeAcrossFilterMode(mode string) string {
	mode = strings.ToUpper(strings.TrimSpace(mode))
	if mode == "OR" || mode == "NOT" {
		return mode
	}
	return "AND"
}

func normalizeValueFilterMode(mode string) string {
	mode = strings.ToUpper(strings.TrimSpace(mode))
	if mode == "AND" || mode == "NOT" {
		return mode
	}
	return "OR"
}

func buildFilterGroup(valueFilterMode string, build func(add func(string, ...interface{}))) (sqlFilterGroup, bool) {
	var conditions []string
	var args []interface{}
	add := func(condition string, values ...interface{}) {
		conditions = append(conditions, condition)
		args = append(args, values...)
	}

	build(add)
	if len(conditions) == 0 {
		return sqlFilterGroup{}, false
	}

	mode := normalizeValueFilterMode(valueFilterMode)
	switch mode {
	case "AND":
		return sqlFilterGroup{condition: "(" + strings.Join(conditions, " AND ") + ")", args: args}, true
	case "NOT":
		return sqlFilterGroup{condition: "NOT (" + strings.Join(conditions, " OR ") + ")", args: args}, true
	default:
		return sqlFilterGroup{condition: "(" + strings.Join(conditions, " OR ") + ")", args: args}, true
	}
}

func buildORFilterGroup(build func(add func(string, ...interface{}))) (sqlFilterGroup, bool) {
	return buildFilterGroup("OR", build)
}

func combineFilterGroups(groups []sqlFilterGroup, filterMode string) (string, []interface{}) {
	if len(groups) == 0 {
		return "", nil
	}

	conditions := make([]string, 0, len(groups))
	args := make([]interface{}, 0)
	for _, group := range groups {
		conditions = append(conditions, group.condition)
		args = append(args, group.args...)
	}

	mode := normalizeAcrossFilterMode(filterMode)
	switch mode {
	case "OR":
		return "(" + strings.Join(conditions, " OR ") + ")", args
	case "NOT":
		return "NOT (" + strings.Join(conditions, " OR ") + ")", args
	default:
		return "(" + strings.Join(conditions, " AND ") + ")", args
	}
}

func buildBulkFilterQuery(user *AppUser, req bulkFilterRequest) (string, []interface{}) {
	query := `
			SELECT b.id
			FROM book b
			JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?`
	args := []interface{}{userIDForScopedRows(user)}
	var conditions []string
	var filterGroups []sqlFilterGroup

	addFilterGroup := func(build func(add func(string, ...interface{}))) {
		if group, ok := buildFilterGroup(req.ValueFilterMode, build); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if req.LibraryID != "" {
		conditions = append(conditions, "b.library_id = ?")
		args = append(args, req.LibraryID)
	}
	if user != nil && !userCanAccessAllData(user) {
		conditions = append(conditions, "l.owner_user_id = ?")
		args = append(args, user.ID)
	}
	conditions = append(conditions, "EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)")
	conditions = append(conditions, bookCatalogAudioVisibilitySQL)
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Author {
			addAuthorFilterCondition(add, "bm.authors", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Series {
			add("COALESCE(bm.series, '') = ?", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range cleanFilterValues(req.Genre, false) {
			addTagOrGenreFilterCondition(add, value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range cleanFilterValues(req.Tags, false) {
			addTagOrGenreFilterCondition(add, value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Format {
			format := strings.ToLower(strings.TrimSpace(value))
			if format != "" {
				add("EXISTS (SELECT 1 FROM book_file filter_bf WHERE filter_bf.book_id = b.id AND filter_bf.missing_at IS NULL AND LOWER(filter_bf.format) = ?)", format)
			}
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Publisher {
			add("COALESCE(bm.publisher, '') = ?", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Language {
			add("COALESCE(bm.language, '') = ?", value)
		}
	})
	if group, ok := buildORFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range req.Status {
			add("COALESCE(rp.status, 'unread') = ?", value)
		}
	}); ok {
		filterGroups = append(filterGroups, group)
	}
	if strings.TrimSpace(req.Query) != "" {
		searchText := `LOWER(
			COALESCE(bm.title, '') || ' ' ||
			COALESCE(bm.authors, '') || ' ' ||
			REPLACE(REPLACE(COALESCE(bm.authors, ''), '.', ''), ' ', '') || ' ' ||
			COALESCE(bm.description, '') || ' ' ||
			COALESCE(bm.series, '') || ' ' ||
			COALESCE(bm.series_number_display, '') || ' ' ||
			CASE WHEN COALESCE(bm.series_number, 0) != 0 THEN CAST(bm.series_number AS TEXT) ELSE '' END || ' ' ||
			COALESCE(bm.isbn, '') || ' ' ||
			COALESCE(bm.asin, '') || ' ' ||
			` + activeFileSearchTextSQL + `
		)`
		for _, token := range filterQueryTokens(req.Query) {
			conditions = append(conditions, searchText+` LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLikePattern(token)+"%")
		}
	}

	if filterCondition, filterArgs := combineFilterGroups(filterGroups, req.FilterMode); filterCondition != "" {
		conditions = append(conditions, filterCondition)
		args = append(args, filterArgs...)
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}

	return query, args
}

func initRoutes(r *chi.Mux) {
	r.Use(securityHeadersMiddleware)
	r.Use(sameOriginMutationMiddleware)

	// Health check - public
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	// Auth routes - public
	r.Route("/api/auth", func(r chi.Router) {
		r.Post("/login", loginHandler)
		r.Post("/logout", logoutHandler)
		r.Get("/check", authCheckHandler)
	})

	// Static files
	FileServer(r, "/_app", http.Dir("./static/_app"))

	// API routes - protected
	r.Route("/api", func(r chi.Router) {
		r.Use(authMiddleware)

		// Books
		r.Route("/books", func(r chi.Router) {
			r.Get("/", getBooksHandler)
			r.Get("/discover", getDiscoverBooksHandler)
			r.Get("/navigation", getBookNavigationHandler)
			r.Post("/bulk-delete", bulkDeleteBooksHandler)
			r.Post("/bulk-delete-by-filter", bulkDeleteByFilterHandler)
			r.Post("/bulk-metadata", bulkUpdateMetadataHandler)
			r.Post("/bulk-metadata/preview", previewBulkMetadataHandler)
			r.Post("/combine", combineBooksHandler)
			r.Route("/{bookID}", func(r chi.Router) {
				r.Get("/", getBookHandler)
				r.Put("/", updateBookHandler)
				r.Patch("/status", updateBookStatusHandler)
				r.Delete("/", deleteBookHandler)
				r.Get("/files", getBookFilesHandler)
				r.Get("/pdf/pages", getPdfPageCountHandler)
				r.Get("/files/{fileID}/download", ServeBookFileByIDHandler)
				r.Get("/files/{fileID}/convert", ConvertBookFileHandler)
				r.Get("/progress", GetReadingProgressHandler)
				r.Put("/progress", UpdateReadingProgressHandler)
				r.Put("/speed-reader", UpdateSpeedReaderProgressHandler)
				r.Post("/reading-sessions", StartReadingPositionSessionHandler)
				r.Get("/reading-sessions/{sessionID}/position", GetReadingPositionSessionHandler)
				r.Put("/reading-sessions/{sessionID}/position", SaveReadingPositionHandler)
				r.Put("/reading-sessions/{sessionID}/activity", UpdateReadingSessionActivityHandler)
				r.Put("/reading-sessions/{sessionID}", EndReadingPositionSessionHandler)
				r.Post("/cover/regenerate", RegenerateBookCoverHandler)
				r.Post("/cover/custom", UploadBookCoverHandler)
				r.Delete("/cover/custom", ResetBookCoverHandler)
				r.Get("/cover/source", PreviewSourceCoverHandler)
				r.Get("/metadata/revisions", ListBookMetadataRevisionsHandler)
				r.Post("/metadata/revisions/{revisionID}/restore", RestoreBookMetadataRevisionHandler)
				r.Get("/annotations", GetAnnotationsHandler)
				r.Post("/annotations", CreateAnnotationHandler)
				r.Delete("/annotations/{id}", DeleteAnnotationHandler)
				r.Get("/bookmarks", GetBookmarksHandler)
				r.Post("/bookmarks", CreateBookmarkHandler)
				r.Delete("/bookmarks/{id}", DeleteBookmarkHandler)
				r.Post("/sessions", StartReadingSessionHandler)
				r.Get("/sessions", GetBookSessionsHandler)
				r.Put("/sessions/{sessionID}", EndReadingSessionHandler)
				r.Delete("/sessions/{sessionID}", DeleteReadingSessionHandler)
				r.Get("/similar", getSimilarBooksHandler)
				r.Get("/continuous", ServeContinuousBookHandler)
				r.Get("/continuous/toc", ServeContinuousTocHandler)
				r.Get("/continuous/media/*", ServeContinuousMediaHandler)
				r.Get("/continuous/styles", ServeContinuousStylesHandler)
			})
		})

		// Libraries
		r.Route("/libraries", func(r chi.Router) {
			r.Get("/", getLibrariesHandler)
			r.Post("/", createLibraryHandler)
			r.Patch("/order", updateLibraryOrderHandler)
			r.Put("/metadata-protection", updateAllLibrariesMetadataProtectionHandler)
			r.Route("/{libraryID}", func(r chi.Router) {
				r.Get("/", getLibraryHandler)
				r.Put("/", updateLibraryHandler)
				r.Delete("/", deleteLibraryHandler)
				r.Post("/scan", scanLibraryHandler)
				r.Post("/protect-metadata", protectLibraryMetadataHandler)
				r.Put("/metadata-protection", updateLibraryMetadataProtectionHandler)
				r.Get("/books", getLibraryBooksHandler)
			})
		})

		// Shelves
		r.Route("/shelves", func(r chi.Router) {
			r.Get("/", getShelvesHandler)
			r.Post("/", createShelfHandler)
			r.Patch("/order", updateShelfOrderHandler)
			r.Route("/{shelfID}", func(r chi.Router) {
				r.Get("/", getShelfHandler)
				r.Put("/", updateShelfHandler)
				r.Delete("/", deleteShelfHandler)
				r.Get("/books", getShelfBooksHandler)
				r.Post("/books", addBookToShelfHandler)
				r.Post("/books/bulk", bulkAddToShelfHandler)
				r.Post("/books/bulk-by-filter", bulkAddToShelfByFilterHandler)
				r.Delete("/books/bulk", bulkRemoveBooksFromShelfHandler)
				r.Delete("/books/{bookID}", removeBookFromShelfHandler)
			})
		})

		// Search
		r.Get("/search", searchBooksHandler)

		// Local audio library and persistent player queue
		r.Route("/audio", func(r chi.Router) {
			r.Get("/items", listAudioItemsHandler)
			r.Post("/items/classify", bulkClassifyAudioHandler)
			r.Route("/items/{audioID}", func(r chi.Router) {
				r.Get("/", getAudioItemHandler)
				r.Put("/", updateAudioItemHandler)
				r.Get("/chapters", getAudioChaptersHandler)
				r.Get("/bookmarks", getAudioBookmarksHandler)
				r.Post("/bookmarks", createAudioBookmarkHandler)
				r.Put("/bookmarks/{bookmarkID}", updateAudioBookmarkHandler)
				r.Delete("/bookmarks/{bookmarkID}", deleteAudioBookmarkHandler)
				r.Put("/listening", updateAudioListeningHandler)
				r.Put("/speed", updateAudioPlaybackSpeedHandler)
			})
			r.Route("/playlists", func(r chi.Router) {
				r.Get("/", listAudioPlaylistsHandler)
				r.Post("/", createAudioPlaylistHandler)
				r.Route("/{playlistID}", func(r chi.Router) {
					r.Put("/", updateAudioPlaylistHandler)
					r.Delete("/", deleteAudioPlaylistHandler)
					r.Get("/items", getAudioPlaylistItemsHandler)
					r.Put("/items", setAudioPlaylistItemsHandler)
				})
			})
			r.Route("/queue", func(r chi.Router) {
				r.Get("/", GetAudioQueueHandler)
				r.Post("/items", AddAudioQueueItemHandler)
				r.Post("/items/bulk", AddAudioQueueItemsBulkHandler)
				r.Put("/replace", ReplaceAudioQueueHandler)
				r.Put("/current", SetAudioQueueCurrentHandler)
				r.Put("/reorder", ReorderAudioQueueHandler)
				r.Delete("/items/{itemID}", DeleteAudioQueueItemHandler)
				r.Delete("/", ClearAudioQueueHandler)
			})
		})

		// Authors and Series
		r.Get("/authors", getAuthorsHandler)
		r.Get("/series", getSeriesHandler)
		r.Get("/filter-options", getFilterOptionsHandler)

		// Metadata management
		r.Get("/metadata/suggestions", getMetadataSuggestionsHandler)

		// Statistics
		r.Get("/folders/roots", getFolderRootsHandler)
		r.Get("/folders/entries", getFolderEntriesHandler)
		r.Get("/folders/selection", getFolderSelectionHandler)
		r.Post("/folders/index", indexFolderHandler)
		r.Get("/dashboard/summary", getDashboardSummaryHandler)
		r.Get("/dashboard/read-next", getReadNextHandler)
		r.Post("/dashboard/read-next/dismiss", dismissReadNextHandler)
		r.Delete("/dashboard/read-next/dismissals", restoreReadNextHandler)
		r.Get("/stats", GetStatsHandler)

		// Reading history
		r.Get("/history", GetReadingHistoryHandler)

		// Admin workflow
		r.Route("/jobs", func(r chi.Router) {
			r.Get("/", ListJobsHandler)
			r.Get("/{jobID}", GetJobHandler)
			r.Post("/{jobID}/cancel", CancelJobHandler)
			r.Post("/{jobID}/pause", PauseScanJobHandler)
			r.Post("/{jobID}/resume", ResumeScanJobHandler)
			r.Post("/metadata-lookup", QueueMetadataLookupJobHandler)
			r.Post("/metadata-apply", QueueMetadataApplyJobHandler)
			r.Delete("/{jobID}", DeleteJobHandler)
		})
		r.Route("/backups", func(r chi.Router) {
			r.Get("/", ListBackupsHandler)
			r.Post("/", CreateBackupHandler)
			r.Post("/{backupName}/restore", RestoreBackupHandler)
			r.Delete("/{backupName}", DeleteBackupHandler)
			r.Get("/{backupName}/download", DownloadBackupHandler)
		})
		r.Route("/notifications", func(r chi.Router) {
			r.Get("/", ListNotificationsHandler)
			r.Delete("/", DeleteAllNotificationsHandler)
			r.Post("/{notificationID}/read", MarkNotificationReadHandler)
			r.Delete("/{notificationID}", DeleteNotificationHandler)
		})
		r.Get("/logs", ListLogsHandler)

		// Metadata enrichment
		r.Get("/providers", ListProvidersHandler)
		r.Get("/metadata/search", SearchMetadataHandler)
		r.Post("/metadata/apply", ApplyMetadataHandler)
		r.Post("/metadata/lock", LockMetadataFieldHandler)
		r.Post("/metadata/unlock", UnlockMetadataFieldHandler)

		// Library scan
		r.Post("/scan", TriggerScanHandler)
		r.Post("/rebuild-fts", RebuildFTSHandler)

		// Settings
		r.Get("/settings", getSettingsHandler)
		r.Get("/settings/reader", getReaderSettingsHandler)
		r.Put("/settings/reader", updateReaderSettingsHandler)
		r.Get("/settings/opds", getOPDSSettingsHandler)
		r.Put("/settings/opds", updateOPDSSettingsHandler)
		r.Put("/settings/book-covers", updateBookCoverSettingsHandler)
		r.Post("/settings/book-covers/regenerate", regenerateBookCoversHandler)
		r.Put("/settings/backups", updateBackupSettingsHandler)
		r.Get("/settings/tasks", getTaskSchedulesHandler)
		r.Put("/settings/tasks/{task}", updateTaskScheduleHandler)
		r.Post("/settings/tasks/{task}/run", runScheduledTaskHandler)
		r.Put("/bookdrop", updateBookdropHandler)

		// Directory browsing
		r.Get("/directories", getDirectoriesHandler)

		// BookDrop
		r.Get("/bookdrop", getBookdropFilesHandler)
		r.Post("/bookdrop/{id}/import", importBookdropFileHandler)
		r.Delete("/bookdrop/{id}", deleteBookdropFileHandler)

		// SSE
		r.Get("/events", handleSSEHandler)

		// File serving for readers
		r.Get("/books/{bookID}/file", ServeBookFileHandler)
		r.Get("/books/{bookID}/processed-file", ServeProcessedBookFileHandler)
		r.Get("/books/{bookID}/text", GetBookTextHandler)
		r.Get("/epub/{bookID}/resource/*", ServeEpubResourceHandler)
		r.Get("/epub/{bookID}/text", GetEpubTextHandler)
		r.Get("/cbx/{bookID}/page/{pageNum}", ServeCbxPageHandler)
		r.Get("/cbx/{bookID}/pages", getCbxPageCountHandler)
		r.Get("/covers/{bookID}", ServeCoverHandler)
		r.Get("/covers/{bookID}/thumb", ServeCoverThumbHandler)
	})

	// OPDS 2 catalog. The authentication document is intentionally public so
	// clients can discover how to authenticate.
	r.With(opdsEnabledMiddleware, opdsAuthMiddleware).Get("/opds", handleOPDSRootHandler)
	r.Route("/opds", func(r chi.Router) {
		r.Use(opdsEnabledMiddleware)
		r.Get("/authentication", handleOPDSAuthenticationHandler)
		r.Group(func(r chi.Router) {
			r.Use(opdsAuthMiddleware)
			r.Get("/", handleOPDSRootHandler)
			r.Get("/catalog", handleOPDSCatalogHandler)
			r.Get("/publications", handleOPDSPublicationsHandler)
			r.Get("/publications/{bookID}", handleOPDSPublicationHandler)
			r.Get("/recent", handleOPDSRecentHandler)
			r.Get("/libraries", handleOPDSLibrariesHandler)
			r.Get("/authors", handleOPDSAuthorsHandler)
			r.Get("/series", handleOPDSSeriesHandler)
			r.Get("/shelves", handleOPDSShelvesHandler)
			r.Get("/search", handleOPDSSearchHandler)
			r.Get("/books/{bookID}/files/{fileID}/download", handleOPDSFileDownloadHandler)
			r.Get("/books/{bookID}/cover", handleOPDSCoverHandler)
			r.Get("/books/{bookID}/thumbnail", handleOPDSThumbnailHandler)
			r.Get("/{id}/download", downloadBookHandler)
		})
	})

	// Kobo sync - protected
	r.Route("/kobo", func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/{token}/auth/checkcheck", handleKoboAuthHandler)
		r.Get("/{token}/v1/library/sync", handleKoboSyncHandler)
		r.Post("/{token}/v1/library/sync", handleKoboSyncHandler)
	})

	// Frontend SPA
	r.Get("/*", serveSPAHandler)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func sameOriginMutationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Host, r.Host) {
			errorResponse(w, http.StatusForbidden, "Cross-origin request denied")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// FileServer sets up a static file server
func FileServer(r chi.Router, path string, root http.FileSystem) {
	prefix := path
	if path != "/" && path[len(path)-1] != '/' {
		r.Get(path, http.RedirectHandler(path+"/", http.StatusMovedPermanently).ServeHTTP)
		path += "/"
	}
	path += "*"

	r.Get(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/_app/immutable/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case r.URL.Path == "/_app/version.json" || r.URL.Path == "/_app/env.js":
			w.Header().Set("Cache-Control", "no-store, max-age=0")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
		case strings.HasPrefix(prefix, "/_app"):
			w.Header().Set("Cache-Control", "no-cache, max-age=0")
		}
		fs := http.StripPrefix(prefix, http.FileServer(root))
		fs.ServeHTTP(w, r)
	}).ServeHTTP)
}

// serveSPAHandler serves the frontend SPA
func serveSPAHandler(w http.ResponseWriter, r *http.Request) {
	cleanPath := filepath.Clean(r.URL.Path)
	if cleanPath == "." || cleanPath == "/" {
		cleanPath = "/index.html"
	}

	staticPath := filepath.Join("./static", strings.TrimPrefix(cleanPath, "/"))
	if info, err := os.Stat(staticPath); err == nil && !info.IsDir() && filepath.Base(staticPath) != "index.html" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeFile(w, r, staticPath)
		return
	}

	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	http.ServeFile(w, r, "./static/index.html")
}

// getBooksHandler lists books with pagination, including reading status
func getBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	libraryID := r.URL.Query().Get("library_id")
	status := r.URL.Query().Get("status")
	searchQuery := strings.TrimSpace(r.URL.Query().Get("q"))
	author := r.URL.Query().Get("author")
	series := r.URL.Query().Get("series")
	genre := r.URL.Query().Get("genre")
	tags := r.URL.Query().Get("tags")
	format := r.URL.Query().Get("format")
	publisher := r.URL.Query().Get("publisher")
	language := r.URL.Query().Get("language")
	pubDate := r.URL.Query().Get("pub_date")
	filterMode := strings.ToUpper(r.URL.Query().Get("filter_mode"))
	valueFilterMode := r.URL.Query().Get("value_filter_mode")
	sortBy := r.URL.Query().Get("sort")
	sortDir := strings.ToLower(r.URL.Query().Get("sort_dir"))
	limitStr := r.URL.Query().Get("limit")
	offsetStr := r.URL.Query().Get("offset")
	discoveryOnly := r.URL.Query().Get("discovery") == "true"
	standardProgressOnly := r.URL.Query().Get("standard_progress") == "true"
	includeTotal := r.URL.Query().Get("include_total") != "false"
	filterMode = normalizeAcrossFilterMode(filterMode)

	// Default limit of 50 for lazy loading
	limit := 50
	if limitStr != "" {
		if parsedLimit, err := strconv.Atoi(limitStr); err == nil && parsedLimit > 0 && parsedLimit <= 200 {
			limit = parsedLimit
		}
	}

	offset := 0
	if offsetStr != "" {
		if parsedOffset, err := strconv.Atoi(offsetStr); err == nil && parsedOffset >= 0 {
			offset = parsedOffset
		}
	}

	baseQuery := `
			FROM book b
			LEFT JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			LEFT JOIN (
				SELECT book_id, MIN(format) AS format
				FROM book_file
			WHERE missing_at IS NULL
			GROUP BY book_id
		) bf ON b.id = bf.book_id`

	args := []interface{}{userIDForScopedRows(current)}
	var conditions []string
	var filterGroups []sqlFilterGroup
	if standardProgressOnly {
		// A saved first-page checkpoint is started even when its percentage is 0.
		// A resume target alone can also come from opening a standard reader after
		// speed reading, so require evidence of an actual standard checkpoint.
		conditions = append(conditions, `rp.file_id IS NOT NULL AND (
			COALESCE(rp.percent, 0) > 0 OR COALESCE(rp.page, 0) > 0
			OR TRIM(COALESCE(rp.cfi, '')) != '' OR COALESCE(rp.standard_updated_at_ms, 0) > 0
		)`)
	}

	queryValues := func(key string, splitComma bool) []string {
		values := r.URL.Query()[key]
		if len(values) == 0 {
			values = []string{r.URL.Query().Get(key)}
		}
		var cleaned []string
		for _, raw := range values {
			if splitComma {
				for _, value := range strings.Split(raw, ",") {
					if trimmed := strings.TrimSpace(value); trimmed != "" {
						cleaned = append(cleaned, trimmed)
					}
				}
				continue
			}
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		return cleaned
	}

	addFilterGroup := func(build func(add func(string, ...interface{}))) {
		if group, ok := buildFilterGroup(valueFilterMode, build); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if libraryID != "" {
		conditions = append(conditions, "b.library_id = ?")
		args = append(args, libraryID)
	}

	if current != nil && !userCanAccessAllData(current) {
		conditions = append(conditions, "l.owner_user_id = ?")
		args = append(args, current.ID)
	}
	conditions = append(conditions, "EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)")
	conditions = append(conditions, bookCatalogAudioVisibilitySQL)
	if discoveryOnly {
		conditions = append(conditions, "COALESCE(l.exclude_from_suggestions, 0) = 0")
	}

	if status != "" {
		if group, ok := buildORFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("status", false) {
				add("COALESCE(rp.status, 'unread') = ?", value)
			}
		}); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if searchQuery != "" {
		searchText := `LOWER(
			COALESCE(bm.title, '') || ' ' ||
			COALESCE(bm.authors, '') || ' ' ||
			REPLACE(REPLACE(COALESCE(bm.authors, ''), '.', ''), ' ', '') || ' ' ||
			COALESCE(bm.description, '') || ' ' ||
			COALESCE(bm.series, '') || ' ' ||
			COALESCE(bm.series_number_display, '') || ' ' ||
			CASE WHEN COALESCE(bm.series_number, 0) != 0 THEN CAST(bm.series_number AS TEXT) ELSE '' END || ' ' ||
			COALESCE(bm.isbn, '') || ' ' ||
			COALESCE(bm.asin, '') || ' ' ||
			` + activeFileSearchTextSQL + `
		)`
		for _, token := range filterQueryTokens(searchQuery) {
			conditions = append(conditions, searchText+` LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLikePattern(token)+"%")
		}
	}

	// Author filter - searches in JSON authors array
	if author != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("author", false) {
				addAuthorFilterCondition(add, "bm.authors", value)
			}
		})
	}

	// Series filter
	if series != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("series", false) {
				add("COALESCE(bm.series, '') = ?", value)
			}
		})
	}

	// Genre filter
	if genre != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("genre", false) {
				addTagOrGenreFilterCondition(add, value)
			}
		})
	}

	// Tags filter
	if tags != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("tags", false) {
				addTagOrGenreFilterCondition(add, value)
			}
		})
	}

	if format != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("format", false) {
				add("EXISTS (SELECT 1 FROM book_file filter_bf WHERE filter_bf.book_id = b.id AND filter_bf.missing_at IS NULL AND LOWER(filter_bf.format) = ?)", strings.ToLower(value))
			}
		})
	}

	// Publisher filter
	if publisher != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("publisher", false) {
				add("COALESCE(bm.publisher, '') = ?", value)
			}
		})
	}

	// Language filter
	if language != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("language", false) {
				add("COALESCE(bm.language, '') = ?", value)
			}
		})
	}

	// Publication date filter (exact match on pub_date field)
	if pubDate != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			add("COALESCE(bm.pub_date, '') = ?", pubDate)
		})
	}

	if filterCondition, filterArgs := combineFilterGroups(filterGroups, filterMode); filterCondition != "" {
		conditions = append(conditions, filterCondition)
		args = append(args, filterArgs...)
	}

	if len(conditions) > 0 {
		baseQuery += " WHERE " + strings.Join(conditions, " AND ")
	}

	query := `
		SELECT b.id, b.library_id, b.added_at,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(bm.cover_updated_on, 0) as cover_updated_on,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), bf.format, '') as format,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       ` + bookHasAudioSQL + ` as has_audio`
	query += baseQuery

	var total int
	if includeTotal {
		countQuery := "SELECT COUNT(*) " + baseQuery
		countArgs := make([]interface{}, len(args))
		copy(countArgs, args)
		err := appDB.QueryRow(countQuery, countArgs...).Scan(&total)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to count books")
			return
		}
	}

	orderBy := bookListOrderBy(sortBy, sortDir)

	queryLimit := limit
	if !includeTotal {
		queryLimit = limit + 1
	}
	query += " ORDER BY " + orderBy + " LIMIT ? OFFSET ?"
	args = append(args, queryLimit, offset)

	rows, err := appDB.Query(query, args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch books")
		return
	}
	defer rows.Close()

	type BookResponse struct {
		ID                  int64   `json:"id"`
		LibraryID           int64   `json:"library_id"`
		AddedAt             int64   `json:"added_at"`
		Title               string  `json:"title"`
		Authors             string  `json:"authors"`
		Series              string  `json:"series,omitempty"`
		SeriesNumber        float64 `json:"series_number,omitempty"`
		SeriesNumberDisplay string  `json:"series_number_display,omitempty"`
		CoverPath           string  `json:"cover_path"`
		CoverUpdatedOn      int64   `json:"cover_updated_on"`
		Status              string  `json:"status"`
		Percent             float64 `json:"percent"`
		Opened              bool    `json:"opened"`
		LastReadAt          int64   `json:"last_read_at"`
		Format              string  `json:"format"`
		ResumeFileID        int64   `json:"resume_file_id,omitempty"`
		HasAudio            bool    `json:"has_audio"`
	}

	type BooksResponse struct {
		Books   []BookResponse `json:"books"`
		Total   *int           `json:"total,omitempty"`
		Offset  int            `json:"offset"`
		Limit   int            `json:"limit"`
		HasMore bool           `json:"has_more"`
	}

	books := []BookResponse{}
	for rows.Next() {
		var b BookResponse
		var opened int
		var hasAudio int
		if err := rows.Scan(&b.ID, &b.LibraryID, &b.AddedAt, &b.Title, &b.Authors, &b.Series, &b.SeriesNumber, &b.SeriesNumberDisplay, &b.CoverPath, &b.CoverUpdatedOn, &b.Status, &b.Percent, &opened, &b.LastReadAt, &b.Format, &b.ResumeFileID, &hasAudio); err != nil {
			continue
		}
		b.Opened = opened == 1
		b.HasAudio = hasAudio == 1
		books = append(books, b)
	}

	hasMore := false
	if includeTotal {
		hasMore = offset+len(books) < total
	} else if len(books) > limit {
		hasMore = true
		books = books[:limit]
	}

	var totalPtr *int
	if includeTotal {
		totalPtr = &total
	}

	jsonResponse(w, http.StatusOK, BooksResponse{
		Books:   books,
		Total:   totalPtr,
		Offset:  offset,
		Limit:   limit,
		HasMore: hasMore,
	})
}

type bookListQuery struct {
	baseQuery string
	args      []interface{}
	orderBy   string
}

func buildBookListQuery(r *http.Request, current *AppUser) bookListQuery {
	libraryID := r.URL.Query().Get("library_id")
	status := r.URL.Query().Get("status")
	searchQuery := strings.TrimSpace(r.URL.Query().Get("q"))
	author := r.URL.Query().Get("author")
	series := r.URL.Query().Get("series")
	genre := r.URL.Query().Get("genre")
	tags := r.URL.Query().Get("tags")
	format := r.URL.Query().Get("format")
	publisher := r.URL.Query().Get("publisher")
	language := r.URL.Query().Get("language")
	pubDate := r.URL.Query().Get("pub_date")
	filterMode := strings.ToUpper(r.URL.Query().Get("filter_mode"))
	valueFilterMode := r.URL.Query().Get("value_filter_mode")
	sortBy := r.URL.Query().Get("sort")
	sortDir := strings.ToLower(r.URL.Query().Get("sort_dir"))
	discoveryOnly := r.URL.Query().Get("discovery") == "true"
	filterMode = normalizeAcrossFilterMode(filterMode)

	baseQuery := `
			FROM book b
			LEFT JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			LEFT JOIN (
				SELECT book_id, MIN(format) AS format
				FROM book_file
			WHERE missing_at IS NULL
			GROUP BY book_id
		) bf ON b.id = bf.book_id`

	args := []interface{}{userIDForScopedRows(current)}
	var conditions []string
	var filterGroups []sqlFilterGroup

	queryValues := func(key string, splitComma bool) []string {
		values := r.URL.Query()[key]
		if len(values) == 0 {
			values = []string{r.URL.Query().Get(key)}
		}
		var cleaned []string
		for _, raw := range values {
			if splitComma {
				for _, value := range strings.Split(raw, ",") {
					if trimmed := strings.TrimSpace(value); trimmed != "" {
						cleaned = append(cleaned, trimmed)
					}
				}
				continue
			}
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		return cleaned
	}

	addFilterGroup := func(build func(add func(string, ...interface{}))) {
		if group, ok := buildFilterGroup(valueFilterMode, build); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if libraryID != "" {
		conditions = append(conditions, "b.library_id = ?")
		args = append(args, libraryID)
	}

	if current != nil && !userCanAccessAllData(current) {
		conditions = append(conditions, "l.owner_user_id = ?")
		args = append(args, current.ID)
	}
	conditions = append(conditions, "EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)")
	if discoveryOnly {
		conditions = append(conditions, "COALESCE(l.exclude_from_suggestions, 0) = 0")
	}

	if status != "" {
		if group, ok := buildORFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("status", false) {
				add("COALESCE(rp.status, 'unread') = ?", value)
			}
		}); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if searchQuery != "" {
		searchText := `LOWER(
			COALESCE(bm.title, '') || ' ' ||
			COALESCE(bm.authors, '') || ' ' ||
			REPLACE(REPLACE(COALESCE(bm.authors, ''), '.', ''), ' ', '') || ' ' ||
			COALESCE(bm.description, '') || ' ' ||
			COALESCE(bm.series, '') || ' ' ||
			COALESCE(bm.series_number_display, '') || ' ' ||
			CASE WHEN COALESCE(bm.series_number, 0) != 0 THEN CAST(bm.series_number AS TEXT) ELSE '' END || ' ' ||
			COALESCE(bm.isbn, '') || ' ' ||
			COALESCE(bm.asin, '') || ' ' ||
			` + activeFileSearchTextSQL + `
		)`
		for _, token := range filterQueryTokens(searchQuery) {
			conditions = append(conditions, searchText+` LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLikePattern(token)+"%")
		}
	}

	if author != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("author", false) {
				addAuthorFilterCondition(add, "bm.authors", value)
			}
		})
	}

	if series != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("series", false) {
				add("COALESCE(bm.series, '') = ?", value)
			}
		})
	}

	if genre != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("genre", false) {
				addTagOrGenreFilterCondition(add, value)
			}
		})
	}

	if tags != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("tags", false) {
				addTagOrGenreFilterCondition(add, value)
			}
		})
	}

	if format != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("format", false) {
				add("EXISTS (SELECT 1 FROM book_file filter_bf WHERE filter_bf.book_id = b.id AND filter_bf.missing_at IS NULL AND LOWER(filter_bf.format) = ?)", strings.ToLower(value))
			}
		})
	}

	if publisher != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("publisher", false) {
				add("COALESCE(bm.publisher, '') = ?", value)
			}
		})
	}

	if language != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			for _, value := range queryValues("language", false) {
				add("COALESCE(bm.language, '') = ?", value)
			}
		})
	}

	if pubDate != "" {
		addFilterGroup(func(add func(string, ...interface{})) {
			add("COALESCE(bm.pub_date, '') = ?", pubDate)
		})
	}

	if filterCondition, filterArgs := combineFilterGroups(filterGroups, filterMode); filterCondition != "" {
		conditions = append(conditions, filterCondition)
		args = append(args, filterArgs...)
	}

	if len(conditions) > 0 {
		baseQuery += " WHERE " + strings.Join(conditions, " AND ")
	}

	orderBy := bookListOrderBy(sortBy, sortDir)

	return bookListQuery{baseQuery: baseQuery, args: args, orderBy: orderBy}
}

func bookListOrderBy(sortBy, sortDir string) string {
	dir := "ASC"
	if strings.EqualFold(sortDir, "desc") {
		dir = "DESC"
	}

	titleSort := titleSortSQL()
	orderBy := titleSort + " " + dir + ", b.id " + dir
	switch sortBy {
	case "random":
		orderBy = "RANDOM()"
	case "authors":
		orderBy = authorsSortSQL() + " " + dir + ", " + titleSort + " ASC, b.id ASC"
	case "added_at":
		orderBy = "b.added_at " + dir + ", b.id " + dir
	case "last_read":
		orderBy = "COALESCE(rp.updated_at, 0) " + dir + ", " + titleSort + " ASC, b.id ASC"
	case "series":
		orderBy = "CASE WHEN COALESCE(bm.series, '') = '' THEN 1 ELSE 0 END ASC, " +
			seriesSortSQL() + " " + dir + ", " +
			"CASE WHEN COALESCE(bm.series_number, 0) = 0 THEN 1 ELSE 0 END ASC, " +
			"bm.series_number " + dir + ", " + titleSort + " ASC, b.id ASC"
	}
	return orderBy
}

func getBookNavigationHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	currentID, err := strconv.ParseInt(r.URL.Query().Get("current_id"), 10, 64)
	if err != nil || currentID <= 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid current book ID")
		return
	}

	direction := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("direction")))
	if direction != "previous" && direction != "next" {
		errorResponse(w, http.StatusBadRequest, "Invalid navigation direction")
		return
	}
	if strings.EqualFold(r.URL.Query().Get("sort"), "random") {
		errorResponse(w, http.StatusBadRequest, "Random order cannot be navigated beyond the loaded snapshot")
		return
	}

	listQuery := buildBookListQuery(r, current)
	rows, err := appDB.Query("SELECT b.id "+listQuery.baseQuery+" ORDER BY "+listQuery.orderBy, listQuery.args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to resolve book navigation")
		return
	}
	defer rows.Close()

	bookIDs := make([]int64, 0)
	currentIndex := -1
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to read book navigation")
			return
		}
		if bookID == currentID {
			currentIndex = len(bookIDs)
		}
		bookIDs = append(bookIDs, bookID)
	}
	if err := rows.Err(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to read book navigation")
		return
	}
	if currentIndex < 0 {
		errorResponse(w, http.StatusNotFound, "Current book is not in this navigation context")
		return
	}

	targetIndex := currentIndex
	if direction == "previous" {
		targetIndex--
	} else {
		targetIndex++
	}

	type navigationResponse struct {
		BookID *int64 `json:"book_id"`
		Index  int    `json:"index"`
		Total  int    `json:"total"`
	}

	if targetIndex < 0 || targetIndex >= len(bookIDs) {
		jsonResponse(w, http.StatusOK, navigationResponse{BookID: nil, Index: currentIndex, Total: len(bookIDs)})
		return
	}

	targetID := bookIDs[targetIndex]
	jsonResponse(w, http.StatusOK, navigationResponse{BookID: &targetID, Index: targetIndex, Total: len(bookIDs)})
}

type BookDetail struct {
	ID                  int64    `json:"id"`
	LibraryID           int64    `json:"library_id"`
	LibraryName         string   `json:"library_name"`
	LibraryProtection   bool     `json:"library_metadata_protection_enabled"`
	AddedAt             int64    `json:"added_at"`
	Title               string   `json:"title"`
	Authors             string   `json:"authors"`
	Series              string   `json:"series"`
	SeriesNumber        float64  `json:"series_number"`
	SeriesNumberDisplay string   `json:"series_number_display"`
	Publisher           string   `json:"publisher"`
	PubDate             string   `json:"pub_date"`
	Description         string   `json:"description"`
	CoverPath           string   `json:"cover_path"`
	CoverSource         string   `json:"cover_source"`
	CoverUpdatedOn      int64    `json:"cover_updated_on"`
	LockedFields        []string `json:"locked_fields"`
	ExtractedFromHash   string   `json:"extracted_from_hash"`
	MetadataUpdatedAt   int64    `json:"metadata_updated_at"`
	Rating              float64  `json:"rating"`
	Genres              string   `json:"genres"`
	Tags                string   `json:"tags"`
	ISBN                string   `json:"isbn"`
	ASIN                string   `json:"asin"`
	Language            string   `json:"language"`
	PageCount           int      `json:"page_count"`
	ComicSpreadFallback string   `json:"comic_spread_fallback"`
	Status              string   `json:"status"`
	Percent             float64  `json:"percent"`
	SpeedReaderPercent  float64  `json:"speed_reader_percent"`
	SpeedReaderFileID   int64    `json:"speed_reader_file_id,omitempty"`
	SpeedReaderFormat   string   `json:"speed_reader_format,omitempty"`
	ResumeFileID        int64    `json:"resume_file_id,omitempty"`
	ResumeFormat        string   `json:"resume_format,omitempty"`
	Format              string   `json:"format,omitempty"`
	Opened              bool     `json:"opened"`
	LibraryPaths        []string `json:"library_paths"`
}

func fetchBookDetail(bookID int64, user *AppUser) (BookDetail, error) {
	var book BookDetail
	var opened int
	var libraryProtection int
	var lockedFieldsJSON string
	err := appDB.QueryRow(`
		SELECT b.id, b.library_id, b.added_at,
		       COALESCE(l.name, '') as library_name,
		       COALESCE(l.metadata_protection_enabled, 0) as library_metadata_protection_enabled,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE(bm.publisher, '') as publisher,
		       COALESCE(bm.pub_date, '') as pub_date,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(bm.cover_source, '') as cover_source,
		       COALESCE(bm.cover_updated_on, 0) as cover_updated_on,
		       COALESCE(bm.locked_fields, '[]') as locked_fields,
		       COALESCE(bm.extracted_from_hash, '') as extracted_from_hash,
		       COALESCE(bm.metadata_updated_at, 0) as metadata_updated_at,
		       COALESCE(bm.rating, 0) as rating,
		       COALESCE(bm.genres, '[]') as genres,
		       COALESCE(bm.tags, '[]') as tags,
		       COALESCE(bm.isbn, '') as isbn,
		       COALESCE(bm.asin, '') as asin,
		       COALESCE(bm.language, '') as language,
		       COALESCE(bm.page_count, 0) as page_count,
		       COALESCE(bm.comic_spread_fallback, 'inherit') as comic_spread_fallback,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       COALESCE(rp.speed_reader_percent, 0) as speed_reader_percent,
		       COALESCE(rp.speed_file_id, 0) as speed_reader_file_id,
		       COALESCE((SELECT speed_bf.format FROM book_file speed_bf WHERE speed_bf.id = rp.speed_file_id AND speed_bf.missing_at IS NULL), '') as speed_reader_format,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), '') as resume_format,
		       COALESCE(
		           (SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL),
		           (SELECT available_bf.format FROM book_file available_bf WHERE available_bf.book_id = b.id AND available_bf.missing_at IS NULL ORDER BY available_bf.format, available_bf.id LIMIT 1),
		           ''
		       ) as format,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened
			FROM book b
			LEFT JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			WHERE b.id = ?
		`, userIDForScopedRows(user), bookID).Scan(
		&book.ID, &book.LibraryID, &book.AddedAt, &book.LibraryName, &libraryProtection,
		&book.Title, &book.Authors, &book.Series, &book.SeriesNumber,
		&book.SeriesNumberDisplay, &book.Publisher, &book.PubDate, &book.Description, &book.CoverPath, &book.CoverSource,
		&book.CoverUpdatedOn, &lockedFieldsJSON, &book.ExtractedFromHash, &book.MetadataUpdatedAt,
		&book.Rating, &book.Genres, &book.Tags, &book.ISBN, &book.ASIN, &book.Language, &book.PageCount, &book.ComicSpreadFallback,
		&book.Status, &book.Percent, &book.SpeedReaderPercent, &book.SpeedReaderFileID, &book.SpeedReaderFormat, &book.ResumeFileID, &book.ResumeFormat, &book.Format, &opened,
	)

	if err != nil {
		return book, err
	}

	book.LibraryProtection = libraryProtection == 1
	book.LockedFields = metaprotection.NormalizeFields(parseMetadataJSONList(lockedFieldsJSON))
	book.Tags = mergeMetadataTagJSON(book.Genres, book.Tags)

	pathRows, err := appDB.Query(`SELECT path FROM library_path WHERE library_id = ? ORDER BY length(path) DESC`, book.LibraryID)
	if err == nil {
		defer pathRows.Close()
		for pathRows.Next() {
			var libraryPath string
			if scanErr := pathRows.Scan(&libraryPath); scanErr == nil && strings.TrimSpace(libraryPath) != "" {
				book.LibraryPaths = append(book.LibraryPaths, libraryPath)
			}
		}
	} else {
		slog.Warn("Failed to fetch library paths for book detail", "book_id", bookID, "library_id", book.LibraryID, "error", err)
	}

	return book, nil
}

func getBookHandler(w http.ResponseWriter, r *http.Request) {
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

	book, err := fetchBookDetail(bookIDInt, current)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book not found")
		return
	}

	jsonResponse(w, http.StatusOK, book)
}

// updateBookHandler updates book metadata
func updateBookHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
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

	var req struct {
		Title               string          `json:"title"`
		Authors             []string        `json:"authors"`
		Series              string          `json:"series"`
		SeriesNumber        json.RawMessage `json:"series_number"`
		Publisher           string          `json:"publisher"`
		PubDate             string          `json:"pub_date"`
		Description         string          `json:"description"`
		Rating              float64         `json:"rating"`
		Status              string          `json:"status"`
		Genres              []string        `json:"genres"`
		Tags                []string        `json:"tags"`
		ISBN                string          `json:"isbn"`
		ASIN                string          `json:"asin"`
		Language            string          `json:"language"`
		PageCount           int             `json:"page_count"`
		ComicSpreadFallback *string         `json:"comic_spread_fallback"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	req.Title = normalizeMetadataScalar(req.Title)
	req.Series = normalizeMetadataScalar(req.Series)
	req.Publisher = normalizeMetadataScalar(req.Publisher)
	req.PubDate = normalizeMetadataScalar(req.PubDate)
	req.Description = normalizeMetadataScalar(req.Description)
	req.Status = normalizeMetadataScalar(req.Status)
	req.ISBN = normalizeMetadataScalar(req.ISBN)
	req.ASIN = normalizeMetadataScalar(req.ASIN)
	req.Language = normalizeMetadataScalar(req.Language)

	if math.IsNaN(req.Rating) || math.IsInf(req.Rating, 0) || req.Rating < 0 || req.Rating > 10 {
		errorResponse(w, http.StatusBadRequest, "Rating must be between 0 and 10")
		return
	}
	if req.PageCount < 0 {
		errorResponse(w, http.StatusBadRequest, "Page count cannot be negative")
		return
	}
	if req.Status != "" && req.Status != "unread" && req.Status != "reading" && req.Status != "finished" {
		errorResponse(w, http.StatusBadRequest, "Invalid reading status")
		return
	}

	seriesNumber, seriesNumberDisplay, err := seriesnum.ParseJSON(req.SeriesNumber)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, err.Error())
		return
	}

	req.Authors = normalizeMetadataStringList(req.Authors)
	req.Genres = normalizeMetadataStringList(req.Genres)
	req.Tags = mergeMetadataTagLists(req.Genres, req.Tags)
	req.Genres = []string{}

	authorsJSON, _ := json.Marshal(req.Authors)
	genresJSON, _ := json.Marshal(req.Genres)
	tagsJSON, _ := json.Marshal(req.Tags)
	comicSpreadFallback := coverprefs.ComicSpreadFallbackInherit
	updateComicSpreadFallback := 0
	if req.ComicSpreadFallback != nil {
		comicSpreadFallback = coverprefs.NormalizeComicSpreadFallback(*req.ComicSpreadFallback, true)
		updateComicSpreadFallback = 1
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start metadata update")
		return
	}
	defer tx.Rollback()

	currentMetadata, metadataExists, err := metaprotection.LoadSnapshot(tx, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load existing metadata")
		return
	}
	changedFields := []string{}
	addChanged := func(field string, changed bool) {
		if changed {
			changedFields = append(changedFields, field)
		}
	}
	addChanged(metaprotection.FieldTitle, currentMetadata.Title != req.Title)
	addChanged(metaprotection.FieldAuthors, !slices.Equal(
		normalizeMetadataStringList(parseMetadataJSONList(currentMetadata.Authors)),
		req.Authors,
	))
	addChanged(metaprotection.FieldSeries, currentMetadata.Series != req.Series)
	addChanged(metaprotection.FieldSeriesNumber,
		currentMetadata.SeriesNumber != seriesNumber || currentMetadata.SeriesNumberDisplay != seriesNumberDisplay)
	addChanged(metaprotection.FieldPublisher, currentMetadata.Publisher != req.Publisher)
	addChanged(metaprotection.FieldPubDate, currentMetadata.PubDate != req.PubDate)
	addChanged(metaprotection.FieldDescription, currentMetadata.Description != req.Description)
	addChanged(metaprotection.FieldRating, currentMetadata.Rating != req.Rating)
	addChanged(metaprotection.FieldTags, !slices.Equal(
		mergeMetadataTagLists(parseMetadataJSONList(currentMetadata.Genres), parseMetadataJSONList(currentMetadata.Tags)),
		req.Tags,
	))
	addChanged(metaprotection.FieldISBN, currentMetadata.ISBN != req.ISBN)
	addChanged(metaprotection.FieldASIN, currentMetadata.ASIN != req.ASIN)
	addChanged(metaprotection.FieldLanguage, currentMetadata.Language != req.Language)
	addChanged(metaprotection.FieldPageCount, currentMetadata.PageCount != int64(req.PageCount))
	changedFields = metaprotection.NormalizeFields(changedFields)

	lockedFields := metaprotection.MergeLocked(currentMetadata.LockedFields, changedFields...)
	metadataUpdatedAt := currentMetadata.MetadataUpdatedAt
	if len(changedFields) > 0 {
		metadataUpdatedAt = time.Now().Unix()
		if metadataExists {
			if err := metaprotection.RecordRevision(tx, currentMetadata, changedFields, "manual_edit", current.ID); err != nil {
				errorResponse(w, http.StatusInternalServerError, "Failed to record metadata revision")
				return
			}
		}
	}

	// Upsert metadata and protect every field the user actually changed.
	_, err = tx.Exec(`
		INSERT INTO book_metadata (book_id, title, authors, series, series_number, series_number_display, publisher, pub_date,
		                           description, rating, genres, tags, isbn, asin, language, page_count, comic_spread_fallback,
		                           locked_fields, metadata_updated_at, owner_user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET
		    title = excluded.title,
		    authors = excluded.authors,
		    series = excluded.series,
		    series_number = excluded.series_number,
		    series_number_display = excluded.series_number_display,
		    publisher = excluded.publisher,
		    pub_date = excluded.pub_date,
		    description = excluded.description,
		    rating = excluded.rating,
		    genres = excluded.genres,
		    tags = excluded.tags,
		    isbn = excluded.isbn,
		    asin = excluded.asin,
		    language = excluded.language,
		    page_count = excluded.page_count,
		    comic_spread_fallback = CASE WHEN ? = 1 THEN excluded.comic_spread_fallback ELSE comic_spread_fallback END,
		    locked_fields = excluded.locked_fields,
		    metadata_updated_at = excluded.metadata_updated_at,
		    owner_user_id = excluded.owner_user_id
	`, bookID, req.Title, string(authorsJSON), req.Series, seriesNumber, seriesNumberDisplay, req.Publisher, req.PubDate,
		req.Description, req.Rating, string(genresJSON), string(tagsJSON), req.ISBN, req.ASIN, req.Language, req.PageCount,
		comicSpreadFallback, lockedFields, metadataUpdatedAt, current.ID, updateComicSpreadFallback)

	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update book metadata")
		return
	}

	// Update reading status if provided
	if req.Status != "" {
		bookIDInt, _ := strconv.ParseInt(bookID, 10, 64)
		_, err = tx.Exec(`
			INSERT INTO reading_progress (book_id, status, percent, updated_at, owner_user_id)
			VALUES (?, ?, 0, 0, ?)
			ON CONFLICT(book_id, owner_user_id) DO UPDATE SET status = excluded.status
		`, bookIDInt, req.Status, current.ID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to update reading status")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit metadata update")
		return
	}

	updatedBook, err := fetchBookDetail(bookIDInt, current)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load updated book metadata")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{"status": "ok", "book": updatedBook})
}

func updateBookStatusHandler(w http.ResponseWriter, r *http.Request) {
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

	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Status != "unread" && req.Status != "reading" && req.Status != "finished" {
		errorResponse(w, http.StatusBadRequest, "Invalid reading status")
		return
	}

	_, err = appDB.Exec(`
			INSERT INTO reading_progress (book_id, status, percent, updated_at, owner_user_id)
			VALUES (?, ?, 0, 0, ?)
			ON CONFLICT(book_id, owner_user_id) DO UPDATE SET
				status = excluded.status
	`, bookIDInt, req.Status, current.ID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update reading status")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status": req.Status,
	})
}

func deleteBookInTx(tx *sql.Tx, bookID int64) (string, error) {
	var coverPath string
	_ = tx.QueryRow("SELECT COALESCE(cover_path, '') FROM book_metadata WHERE book_id = ?", bookID).Scan(&coverPath)

	for _, stmt := range []string{
		"DELETE FROM book_shelf WHERE book_id = ?",
		"DELETE FROM annotation WHERE book_id = ?",
		"DELETE FROM bookmark WHERE book_id = ?",
		"DELETE FROM reading_session WHERE book_id = ?",
		"DELETE FROM reading_progress WHERE book_id = ?",
		"DELETE FROM notebook_entry WHERE book_id = ?",
		"DELETE FROM bookdrop_file WHERE id IN (SELECT id FROM bookdrop_file WHERE path IN (SELECT path FROM book_file WHERE book_id = ?))",
		"DELETE FROM book_metadata WHERE book_id = ?",
		"DELETE FROM book_file WHERE book_id = ?",
		"DELETE FROM book WHERE id = ?",
	} {
		if _, err := tx.Exec(stmt, bookID); err != nil {
			return "", err
		}
	}

	if coverPath != "" {
		var remaining int
		if err := tx.QueryRow("SELECT COUNT(*) FROM book_metadata WHERE cover_path = ?", coverPath).Scan(&remaining); err == nil && remaining > 0 {
			coverPath = ""
		}
	}

	return coverPath, nil
}

// deleteBookHandler deletes a book and all associated data
func deleteBookHandler(w http.ResponseWriter, r *http.Request) {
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

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start delete transaction")
		return
	}
	defer tx.Rollback()

	coverPath, err := deleteBookInTx(tx, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to delete book")
		return
	}

	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit book deletion")
		return
	}

	// Remove cover file if present and no longer referenced (best effort)
	if coverPath != "" {
		_ = os.Remove(coverPath)
	}
	invalidateCoverThumbs(bookIDInt)

	w.WriteHeader(http.StatusNoContent)
}

// bulkDeleteBooksHandler deletes multiple books
func bulkDeleteBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	var req struct {
		BookIDs []int64 `json:"book_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.BookIDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid request: book_ids array is required")
		return
	}

	authorizedIDs := make([]int64, 0, len(req.BookIDs))
	seen := make(map[int64]bool, len(req.BookIDs))
	for _, bookID := range req.BookIDs {
		if seen[bookID] {
			continue
		}
		seen[bookID] = true
		allowed, err := canAccessBook(current, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
			return
		}
		if !allowed {
			continue
		}
		authorizedIDs = append(authorizedIDs, bookID)
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start delete transaction")
		return
	}
	defer tx.Rollback()

	coverPaths := make([]string, 0, len(authorizedIDs))
	deleted := 0
	for _, bookID := range authorizedIDs {
		coverPath, err := deleteBookInTx(tx, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to delete books")
			return
		}
		if coverPath != "" {
			coverPaths = append(coverPaths, coverPath)
		}
		deleted++
	}

	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit book deletions")
		return
	}

	for _, coverPath := range coverPaths {
		_ = os.Remove(coverPath)
	}

	jsonResponse(w, http.StatusOK, map[string]int{"deleted": deleted})
}

// bulkDeleteByFilterHandler deletes books matching filter criteria
func bulkDeleteByFilterHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	var req bulkFilterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request")
		return
	}

	// Build query to find matching book IDs
	filterQuery, filterArgs := buildBulkFilterQuery(current, req)

	rows, err := appDB.Query(filterQuery, filterArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to find books")
		return
	}

	var bookIDs []int64
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			rows.Close()
			errorResponse(w, http.StatusInternalServerError, "Failed to scan matching books")
			return
		}
		bookIDs = append(bookIDs, bookID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		errorResponse(w, http.StatusInternalServerError, "Failed to read matching books")
		return
	}
	rows.Close()

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start delete transaction")
		return
	}
	defer tx.Rollback()

	coverPaths := make([]string, 0, len(bookIDs))
	deleted := 0
	for _, bookID := range bookIDs {
		coverPath, err := deleteBookInTx(tx, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to delete books")
			return
		}
		if coverPath != "" {
			coverPaths = append(coverPaths, coverPath)
		}
		deleted++
	}

	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit book deletions")
		return
	}

	for _, coverPath := range coverPaths {
		_ = os.Remove(coverPath)
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{"deleted": deleted, "filter_applied": true})
}

// bulkAddToShelfHandler adds multiple books to a shelf
func bulkAddToShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfID := chi.URLParam(r, "shelfID")
	allowed, err := canAccessShelf(current, mustInt64(shelfID))
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	if rejectMagicShelfMembershipMutation(w, shelfID) {
		return
	}

	var req struct {
		BookIDs []int64 `json:"book_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.BookIDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid request: book_ids array is required")
		return
	}

	added := 0
	for _, bookID := range req.BookIDs {
		bookAllowed, err := canAccessBook(current, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
			return
		}
		if !bookAllowed {
			continue
		}

		result, err := appDB.Exec(`
			INSERT OR IGNORE INTO book_shelf (book_id, shelf_id) VALUES (?, ?)
		`, bookID, shelfID)
		if err == nil {
			affected, _ := result.RowsAffected()
			added += int(affected)
		}
	}

	jsonResponse(w, http.StatusOK, map[string]int{"added": added})
}

// bulkAddToShelfByFilterHandler adds all books matching filter to a shelf
func bulkAddToShelfByFilterHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfID := chi.URLParam(r, "shelfID")
	allowed, err := canAccessShelf(current, mustInt64(shelfID))
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	if rejectMagicShelfMembershipMutation(w, shelfID) {
		return
	}

	var req bulkFilterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request")
		return
	}

	// Build query to find matching book IDs
	filterQuery, filterArgs := buildBulkFilterQuery(current, req)

	rows, err := appDB.Query(filterQuery, filterArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to find books")
		return
	}
	defer rows.Close()

	added := 0
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err == nil {
			result, err := appDB.Exec(`
				INSERT OR IGNORE INTO book_shelf (book_id, shelf_id) VALUES (?, ?)
			`, bookID, shelfID)
			if err == nil {
				affected, _ := result.RowsAffected()
				added += int(affected)
			}
		}
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{"added": added, "filter_applied": true})
}

func getBookFilesHandler(w http.ResponseWriter, r *http.Request) {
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

	rows, err := appDB.Query(`
		SELECT id, path, format, size, hash, last_modified, missing_at
		FROM book_file WHERE book_id = ?
		ORDER BY id
	`, bookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch files")
		return
	}
	defer rows.Close()

	type FileResponse struct {
		Availability fileAvailability `json:"availability"`
		ID           int64            `json:"id"`
		Path         string           `json:"path"`
		Format       string           `json:"format"`
		Size         int64            `json:"size"`
		Hash         string           `json:"hash"`
		LastModified int64            `json:"last_modified"`
	}

	files := []FileResponse{}
	for rows.Next() {
		var f FileResponse
		var missingAt sql.NullInt64
		if err := rows.Scan(&f.ID, &f.Path, &f.Format, &f.Size, &f.Hash, &f.LastModified, &missingAt); err != nil {
			continue
		}
		f.Availability = checkFileAvailability(f.Path)
		if missingAt.Valid && f.Availability.Code == "available" {
			f.Availability = fileAvailability{"scan_required", "This file was marked missing by a previous scan. Rescan its library to restore reading access."}
		}
		files = append(files, f)
	}

	if err := rows.Err(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch files")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, http.StatusOK, files)
}

// getSimilarBooksHandler returns similar books using hierarchical fallback matching
func getSimilarBooksHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
	current := getUserFromContext(r.Context())
	limitStr := r.URL.Query().Get("limit")
	limit := 6
	if limitStr != "" {
		if parsedLimit, err := strconv.Atoi(limitStr); err == nil && parsedLimit > 0 && parsedLimit <= 20 {
			limit = parsedLimit
		}
	}

	var targetTitle, targetGenres, targetTags, targetAuthors, targetPublisher, targetSeries string
	var targetLibraryID *int64
	err := appDB.QueryRow(`
		SELECT COALESCE(bm.title, ''), COALESCE(bm.genres, '[]'), COALESCE(bm.tags, '[]'), 
		       COALESCE(bm.authors, '[]'), COALESCE(bm.publisher, ''), COALESCE(bm.series, ''),
		       b.library_id
		FROM book b
		JOIN book_metadata bm ON b.id = bm.book_id
		WHERE b.id = ?
	`, bookID).Scan(&targetTitle, &targetGenres, &targetTags, &targetAuthors, &targetPublisher, &targetSeries, &targetLibraryID)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Book not found")
		return
	}

	var targetGenreList, targetTagList, targetAuthorList []string
	json.Unmarshal([]byte(targetGenres), &targetGenreList)
	json.Unmarshal([]byte(targetTags), &targetTagList)
	json.Unmarshal([]byte(targetAuthors), &targetAuthorList)

	type scoredBook struct {
		ID             int64
		Title          string
		Authors        string
		CoverPath      string
		CoverUpdatedOn int64
		Format         string
		Score          int
		MatchType      string
	}

	genreParts := make(map[string]bool)
	for _, g := range targetGenreList {
		parts := strings.Split(g, ".")
		for i := range parts {
			genreParts[strings.Join(parts[:i+1], ".")] = true
		}
	}

	rows, err := appDB.Query(`
		SELECT b.id, COALESCE(bm.title, ''), COALESCE(bm.authors, '[]'), COALESCE(bm.cover_path, ''),
		       COALESCE(bm.cover_updated_on, 0),
		       COALESCE(bm.genres, '[]'), COALESCE(bm.tags, '[]'), COALESCE(bm.publisher, ''),
		       (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id ORDER BY bf.format ASC LIMIT 1) as format
		FROM book b
		JOIN library l ON b.library_id = l.id
		JOIN book_metadata bm ON b.id = bm.book_id
		WHERE b.id != ?
		  AND COALESCE(l.exclude_from_suggestions, 0) = 0
		  AND `+bookCatalogAudioVisibilitySQL+`
		  AND `+func() string { clause, _ := userOwnershipClause(current, "l"); return clause }()+`
	`, append([]interface{}{bookID}, func() []interface{} { _, args := userOwnershipClause(current, "l"); return args }()...)...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch books")
		return
	}
	defer rows.Close()

	tagMatches := []scoredBook{}
	genreMatches := []scoredBook{}
	authorMatches := []scoredBook{}
	publisherMatches := []scoredBook{}
	similarNameMatches := []scoredBook{}
	libraryMatches := []scoredBook{}
	allBooks := []scoredBook{}

	titleWords := strings.Fields(strings.ToLower(targetTitle))

	for rows.Next() {
		var id int64
		var title, authors, coverPath, genres, tags, publisher, format string
		var coverUpdatedOn int64
		if err := rows.Scan(&id, &title, &authors, &coverPath, &coverUpdatedOn, &genres, &tags, &publisher, &format); err != nil {
			continue
		}

		var bookGenreList, bookTagList, bookAuthorList []string
		json.Unmarshal([]byte(genres), &bookGenreList)
		json.Unmarshal([]byte(tags), &bookTagList)
		json.Unmarshal([]byte(authors), &bookAuthorList)

		score := 0
		matchType := ""

		for _, tag := range bookTagList {
			for _, targetTag := range targetTagList {
				if strings.EqualFold(strings.TrimSpace(tag), strings.TrimSpace(targetTag)) {
					score += 30
					matchType = "tag"
					break
				}
			}
		}

		bookGenrePartSet := make(map[string]bool)
		for _, g := range bookGenreList {
			parts := strings.Split(g, ".")
			for i := range parts {
				bookGenrePartSet[strings.Join(parts[:i+1], ".")] = true
			}
		}
		bestGenreMatch := 0
		for gp := range bookGenrePartSet {
			if genreParts[gp] {
				matchScore := 20
				if bestGenreMatch < matchScore {
					bestGenreMatch = matchScore
					if matchType == "" {
						matchType = "genre"
					}
				}
				score += matchScore
			}
		}

		for _, author := range bookAuthorList {
			for _, targetAuthor := range targetAuthorList {
				if authorNamesMatch(author, targetAuthor) {
					score += 50
					if matchType == "" {
						matchType = "author"
					}
					break
				}
			}
		}

		if targetPublisher != "" && strings.EqualFold(strings.TrimSpace(publisher), strings.TrimSpace(targetPublisher)) {
			score += 10
			if matchType == "" {
				matchType = "publisher"
			}
		}

		titleLower := strings.ToLower(title)
		titleWordCount := 0
		for _, word := range titleWords {
			if len(word) > 3 && strings.Contains(titleLower, word) {
				titleWordCount++
			}
		}
		if titleWordCount >= 2 {
			score += 15
			if matchType == "" {
				matchType = "title"
			}
		}

		allBooks = append(allBooks, scoredBook{
			ID:             id,
			Title:          title,
			Authors:        authors,
			CoverPath:      coverPath,
			CoverUpdatedOn: coverUpdatedOn,
			Format:         format,
			Score:          score,
			MatchType:      matchType,
		})

		if score >= 30 {
			tagMatches = append(tagMatches, scoredBook{
				ID: id, Title: title, Authors: authors, CoverPath: coverPath, CoverUpdatedOn: coverUpdatedOn, Format: format, Score: score, MatchType: matchType,
			})
		}
		if score >= 20 {
			genreMatches = append(genreMatches, scoredBook{
				ID: id, Title: title, Authors: authors, CoverPath: coverPath, CoverUpdatedOn: coverUpdatedOn, Format: format, Score: score, MatchType: matchType,
			})
		}
		if score >= 50 {
			authorMatches = append(authorMatches, scoredBook{
				ID: id, Title: title, Authors: authors, CoverPath: coverPath, CoverUpdatedOn: coverUpdatedOn, Format: format, Score: score, MatchType: matchType,
			})
		}
		if score >= 10 {
			publisherMatches = append(publisherMatches, scoredBook{
				ID: id, Title: title, Authors: authors, CoverPath: coverPath, CoverUpdatedOn: coverUpdatedOn, Format: format, Score: score, MatchType: matchType,
			})
		}
		if score >= 15 {
			similarNameMatches = append(similarNameMatches, scoredBook{
				ID: id, Title: title, Authors: authors, CoverPath: coverPath, CoverUpdatedOn: coverUpdatedOn, Format: format, Score: score, MatchType: matchType,
			})
		}
	}

	sort.Slice(tagMatches, func(i, j int) bool {
		if tagMatches[i].Score == tagMatches[j].Score {
			return tagMatches[i].ID < tagMatches[j].ID
		}
		return tagMatches[i].Score > tagMatches[j].Score
	})
	sort.Slice(genreMatches, func(i, j int) bool {
		if genreMatches[i].Score == genreMatches[j].Score {
			return genreMatches[i].ID < genreMatches[j].ID
		}
		return genreMatches[i].Score > genreMatches[j].Score
	})
	sort.Slice(authorMatches, func(i, j int) bool {
		if authorMatches[i].Score == authorMatches[j].Score {
			return authorMatches[i].ID < authorMatches[j].ID
		}
		return authorMatches[i].Score > authorMatches[j].Score
	})
	sort.Slice(publisherMatches, func(i, j int) bool {
		if publisherMatches[i].Score == publisherMatches[j].Score {
			return publisherMatches[i].ID < publisherMatches[j].ID
		}
		return publisherMatches[i].Score > publisherMatches[j].Score
	})
	sort.Slice(similarNameMatches, func(i, j int) bool {
		if similarNameMatches[i].Score == similarNameMatches[j].Score {
			return similarNameMatches[i].ID < similarNameMatches[j].ID
		}
		return similarNameMatches[i].Score > similarNameMatches[j].Score
	})
	sort.Slice(allBooks, func(i, j int) bool {
		if allBooks[i].Score == allBooks[j].Score {
			return allBooks[i].ID < allBooks[j].ID
		}
		return allBooks[i].Score > allBooks[j].Score
	})

	seen := make(map[int64]bool)
	result := []scoredBook{}

	addToResult := func(books []scoredBook, needed int) int {
		count := 0
		for _, book := range books {
			if !seen[book.ID] && count < needed {
				result = append(result, book)
				seen[book.ID] = true
				count++
			}
		}
		return count
	}

	remaining := limit
	remaining -= addToResult(tagMatches, remaining)
	remaining -= addToResult(genreMatches, remaining)
	remaining -= addToResult(authorMatches, remaining)
	remaining -= addToResult(publisherMatches, remaining)
	remaining -= addToResult(similarNameMatches, remaining)
	remaining -= addToResult(libraryMatches, remaining)
	remaining -= addToResult(allBooks, remaining)

	type SimilarBook struct {
		ID             int64   `json:"id"`
		Title          string  `json:"title"`
		Authors        string  `json:"authors"`
		CoverPath      string  `json:"cover_path"`
		CoverUpdatedOn int64   `json:"cover_updated_on"`
		Format         string  `json:"format"`
		Percent        float64 `json:"percent"`
		Status         string  `json:"status"`
		Opened         bool    `json:"opened"`
		Score          int     `json:"score"`
		MatchType      string  `json:"match_type"`
		ResumeFileID   int64   `json:"resume_file_id,omitempty"`
	}

	type similarProgress struct {
		Status  string
		Percent float64
		FileID  int64
		Format  string
	}
	progressByID := map[int64]similarProgress{}
	if len(result) > 0 {
		placeholders := make([]string, len(result))
		args := make([]interface{}, 0, len(result)+1)
		args = append(args, userIDForScopedRows(current))
		for i, c := range result {
			placeholders[i] = "?"
			args = append(args, c.ID)
		}
		progressRows, progressErr := appDB.Query(`
			SELECT rp.book_id, COALESCE(rp.status, 'unread'), COALESCE(rp.percent, 0), COALESCE(rp.file_id, 0), COALESCE(bf.format, '')
			FROM reading_progress rp
			LEFT JOIN book_file bf ON bf.id = rp.file_id AND bf.missing_at IS NULL
			WHERE rp.owner_user_id = ? AND rp.book_id IN (`+strings.Join(placeholders, ",")+`)
		`, args...)
		if progressErr == nil {
			defer progressRows.Close()
			for progressRows.Next() {
				var bookID int64
				var progress similarProgress
				if err := progressRows.Scan(&bookID, &progress.Status, &progress.Percent, &progress.FileID, &progress.Format); err == nil {
					progressByID[bookID] = progress
				}
			}
		}
	}

	similarResult := make([]SimilarBook, len(result))
	for i, c := range result {
		progress, opened := progressByID[c.ID]
		format := c.Format
		if progress.Format != "" {
			format = progress.Format
		}
		similarResult[i] = SimilarBook{
			ID:             c.ID,
			Title:          c.Title,
			Authors:        c.Authors,
			CoverPath:      c.CoverPath,
			CoverUpdatedOn: c.CoverUpdatedOn,
			Format:         format,
			Percent:        progress.Percent,
			Status:         progress.Status,
			Opened:         opened,
			Score:          c.Score,
			MatchType:      c.MatchType,
			ResumeFileID:   progress.FileID,
		}
	}

	jsonResponse(w, http.StatusOK, similarResult)
}

// Library handlers
func normalizeLibraryMediaScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "books", "audio":
		return strings.ToLower(strings.TrimSpace(scope))
	default:
		return "mixed"
	}
}

func getLibrariesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(`
		SELECT l.id, l.name, COALESCE(l.icon, '') as icon,
		       COALESCE(l.exclude_from_suggestions, 0) as exclude_from_suggestions,
		       COALESCE(l.comic_spread_fallback, 'inherit') as comic_spread_fallback,
		       COALESCE(l.metadata_protection_enabled, 0) as metadata_protection_enabled,
		       COALESCE(l.audio_default_category, 'audiobook') as audio_default_category,
		       COALESCE(l.media_scope, 'mixed') as media_scope,
		       COALESCE(l.sort_order, 0) as sort_order,
		       COUNT(DISTINCT CASE WHEN bf.id IS NOT NULL THEN b.id END) as book_count
		FROM library l
		LEFT JOIN book b ON l.id = b.library_id
		LEFT JOIN book_file bf ON bf.book_id = b.id AND bf.missing_at IS NULL
		WHERE `+ownerClause+`
		GROUP BY l.id, l.name, l.icon, l.exclude_from_suggestions, l.comic_spread_fallback,
		         l.metadata_protection_enabled, l.audio_default_category, l.media_scope, l.sort_order
		ORDER BY CASE WHEN COALESCE(l.sort_order, 0) = 0 THEN 1 ELSE 0 END, l.sort_order, l.name
	`, ownerArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch libraries")
		return
	}
	defer rows.Close()

	type LibraryResponse struct {
		ID                     int64  `json:"id"`
		Name                   string `json:"name"`
		Icon                   string `json:"icon"`
		ExcludeFromSuggestions bool   `json:"exclude_from_suggestions"`
		ComicSpreadFallback    string `json:"comic_spread_fallback"`
		MetadataProtection     bool   `json:"metadata_protection_enabled"`
		AudioDefaultCategory   string `json:"audio_default_category"`
		MediaScope             string `json:"media_scope"`
		SortOrder              int64  `json:"sort_order"`
		BookCount              int64  `json:"book_count"`
		IsImporting            bool   `json:"is_importing"`
	}

	libraries := []LibraryResponse{}
	for rows.Next() {
		var lib LibraryResponse
		var excludeFromSuggestions int
		var metadataProtection int
		if err := rows.Scan(
			&lib.ID,
			&lib.Name,
			&lib.Icon,
			&excludeFromSuggestions,
			&lib.ComicSpreadFallback,
			&metadataProtection,
			&lib.AudioDefaultCategory,
			&lib.MediaScope,
			&lib.SortOrder,
			&lib.BookCount,
		); err != nil {
			continue
		}
		lib.ExcludeFromSuggestions = excludeFromSuggestions == 1
		lib.MetadataProtection = metadataProtection == 1
		lib.IsImporting = isLibraryScanning(lib.ID)
		libraries = append(libraries, lib)
	}

	jsonResponse(w, http.StatusOK, libraries)
}

func getLibraryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	libraryID := chi.URLParam(r, "libraryID")
	ownerClause, ownerArgs := userOwnershipClause(current, "l")

	type LibraryResponse struct {
		ID                     int64    `json:"id"`
		Name                   string   `json:"name"`
		Icon                   string   `json:"icon"`
		ExcludeFromSuggestions bool     `json:"exclude_from_suggestions"`
		ComicSpreadFallback    string   `json:"comic_spread_fallback"`
		MetadataProtection     bool     `json:"metadata_protection_enabled"`
		AudioDefaultCategory   string   `json:"audio_default_category"`
		MediaScope             string   `json:"media_scope"`
		BookCount              int64    `json:"book_count"`
		Paths                  []string `json:"paths"`
	}

	var lib LibraryResponse
	query := `
		SELECT l.id, l.name, COALESCE(l.icon, '') as icon,
		       COALESCE(l.exclude_from_suggestions, 0) as exclude_from_suggestions,
		       COALESCE(l.comic_spread_fallback, 'inherit') as comic_spread_fallback,
		       COALESCE(l.metadata_protection_enabled, 0) as metadata_protection_enabled,
		       COALESCE(l.audio_default_category, 'audiobook') as audio_default_category,
		       COALESCE(l.media_scope, 'mixed') as media_scope,
		       COUNT(DISTINCT CASE WHEN bf.id IS NOT NULL THEN b.id END) as book_count
		FROM library l
		LEFT JOIN book b ON l.id = b.library_id
		LEFT JOIN book_file bf ON bf.book_id = b.id AND bf.missing_at IS NULL
		WHERE l.id = ? AND ` + ownerClause + `
		GROUP BY l.id, l.exclude_from_suggestions, l.comic_spread_fallback, l.metadata_protection_enabled, l.audio_default_category, l.media_scope
	`
	var excludeFromSuggestions int
	var metadataProtection int
	err := appDB.QueryRow(query, append([]interface{}{libraryID}, ownerArgs...)...).Scan(
		&lib.ID,
		&lib.Name,
		&lib.Icon,
		&excludeFromSuggestions,
		&lib.ComicSpreadFallback,
		&metadataProtection,
		&lib.AudioDefaultCategory,
		&lib.MediaScope,
		&lib.BookCount,
	)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Library not found")
		return
	}
	lib.ExcludeFromSuggestions = excludeFromSuggestions == 1
	lib.MetadataProtection = metadataProtection == 1

	rows, _ := appDB.Query(`
		SELECT lp.path
		FROM library_path lp
		JOIN library l ON lp.library_id = l.id
		WHERE lp.library_id = ? AND `+ownerClause+`
	`, append([]interface{}{libraryID}, ownerArgs...)...)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var p string
			rows.Scan(&p)
			lib.Paths = append(lib.Paths, p)
		}
	}

	jsonResponse(w, http.StatusOK, lib)
}

func getLibraryBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	libraryID := chi.URLParam(r, "libraryID")
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit := 200
	offset := (page - 1) * limit

	rows, err := appDB.Query(`
		SELECT b.id, b.library_id, b.added_at,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent
			FROM book b
			JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			WHERE b.library_id = ? AND `+ownerClause+`
		  AND EXISTS (SELECT 1 FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL)
		ORDER BY b.added_at DESC
		LIMIT ? OFFSET ?
		`, append([]interface{}{userIDForScopedRows(current), libraryID}, append(ownerArgs, limit, offset)...)...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch books")
		return
	}
	defer rows.Close()

	type BookResponse struct {
		ID        int64   `json:"id"`
		LibraryID int64   `json:"library_id"`
		AddedAt   int64   `json:"added_at"`
		Title     string  `json:"title"`
		Authors   string  `json:"authors"`
		CoverPath string  `json:"cover_path"`
		Status    string  `json:"status"`
		Percent   float64 `json:"percent"`
	}

	books := []BookResponse{}
	for rows.Next() {
		var b BookResponse
		if err := rows.Scan(&b.ID, &b.LibraryID, &b.AddedAt, &b.Title, &b.Authors, &b.CoverPath, &b.Status, &b.Percent); err != nil {
			continue
		}
		books = append(books, b)
	}

	jsonResponse(w, http.StatusOK, books)
}

func getFirstAvailableLibraryID(database *db.DB) (int64, error) {
	rows, err := database.Query(`SELECT id FROM library ORDER BY id`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	used := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		used[id] = true
	}

	for i := int64(1); ; i++ {
		if !used[i] {
			return i, nil
		}
	}
}

func isLibraryScanning(libraryID int64) bool {
	scanningLibrariesMu.RLock()
	scanning := scanningLibraries[libraryID]
	scanningLibrariesMu.RUnlock()
	if scanning {
		return true
	}
	return hasActiveLibraryScanJob(libraryID)
}

func markLibraryScanning(libraryID int64, scanning bool) {
	scanningLibrariesMu.Lock()
	defer scanningLibrariesMu.Unlock()
	if scanning {
		scanningLibraries[libraryID] = true
		return
	}
	delete(scanningLibraries, libraryID)
}

func hasActiveLibraryScanJob(libraryID int64) bool {
	_, ok := activeLibraryScanJobForLibrary(libraryID)
	return ok
}

func libraryScanDedupeKey(libraryID int64) string {
	return fmt.Sprintf("library_scan:library:%d", libraryID)
}

func activeLibraryScanJobForLibrary(libraryID int64) (int64, bool) {
	if appDB == nil {
		return 0, false
	}

	var jobID int64
	err := appDB.QueryRow(`
		SELECT id
		FROM metadata_job
		WHERE dedupe_key = ?
		  AND status IN ('queued', 'running', 'cancelling', 'pausing', 'paused')
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, libraryScanDedupeKey(libraryID)).Scan(&jobID)
	if err == nil {
		return jobID, true
	}

	rows, err := appDB.Query(`
		SELECT id, COALESCE(payload_json, '')
		FROM metadata_job
		WHERE job_type = ? AND dedupe_key IS NULL AND status IN ('queued', 'running', 'cancelling', 'pausing', 'paused')
		ORDER BY created_at DESC
		LIMIT 100
	`, "library_scan")
	if err != nil {
		return 0, false
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var payloadRaw string
		if err := rows.Scan(&id, &payloadRaw); err != nil || strings.TrimSpace(payloadRaw) == "" {
			continue
		}
		var payload struct {
			LibraryID int64 `json:"library_id"`
		}
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err == nil && payload.LibraryID == libraryID {
			return id, true
		}
	}
	return 0, false
}

func queueLibraryScan(libraryID int64, paths []string) (int64, bool, bool, error) {
	return queueLibraryScanWithWorker(libraryID, paths, true)
}

func queueLibraryScanWithWorker(libraryID int64, paths []string, startWorker bool) (int64, bool, bool, error) {
	if jobID, ok := activeLibraryScanJobForLibrary(libraryID); ok {
		return jobID, false, ok, nil
	}

	var libraryName string
	if err := appDB.QueryRow(`SELECT name FROM library WHERE id = ?`, libraryID).Scan(&libraryName); err != nil {
		libraryName = fmt.Sprintf("Library %d", libraryID)
	}

	now := time.Now().Unix()
	title := fmt.Sprintf("Scan library: %s", libraryName)
	payload, _ := json.Marshal(map[string]any{
		"library_id":   libraryID,
		"library_name": libraryName,
		"paths":        paths,
	})
	dedupeKey := libraryScanDedupeKey(libraryID)
	jobResult, err := appDB.Exec(`
		INSERT OR IGNORE INTO metadata_job (
			job_type, title, status, payload_json,
			total_items, completed_items, failed_items, created_at, dedupe_key
		) VALUES (?, ?, ?, ?, 0, 0, 0, ?, ?)
	`, "library_scan", title, "queued", nullString(payload), now, dedupeKey)
	if err != nil {
		return 0, false, false, err
	}
	if affected, _ := jobResult.RowsAffected(); affected == 0 {
		if jobID, ok := activeLibraryScanJobForLibrary(libraryID); ok {
			return jobID, false, true, nil
		}
		return 0, false, false, fmt.Errorf("scan job already exists but could not be loaded")
	}
	jobID, _ := jobResult.LastInsertId()
	createAdminNotification(
		"library_scan_queued",
		title,
		"Queued a library scan.",
		"/settings?tab=jobs",
	)
	recordAppLog("info", "library", "Queued library scan", map[string]any{
		"job_id":     jobID,
		"library_id": libraryID,
	})

	if startWorker {
		signalLibraryScanWorker()
	}

	return jobID, true, false, nil
}

func requeueInterruptedLibraryScans() {
	if appDB == nil {
		return
	}
	now := time.Now().Unix()
	_, cancelErr := appDB.Exec(`
		UPDATE metadata_job
		SET status = 'cancelled', completed_at = COALESCE(completed_at, ?)
		WHERE job_type = 'library_scan'
		  AND status = 'cancelling'
		  AND completed_at IS NULL
	`, now)
	if cancelErr != nil {
		slog.Warn("Failed to finalize interrupted cancelling library scans", "error", cancelErr)
	}
	_, err := appDB.Exec(`
		UPDATE metadata_job
		SET status = CASE WHEN status = 'pausing' THEN 'paused' ELSE 'queued' END, started_at = NULL, recovered_at = strftime('%s','now'), result_json=json_set(COALESCE(result_json,'{}'),'$.recovered_after_restart',json('true'))
		WHERE job_type = 'library_scan'
		  AND status IN ('running','pausing')
		  AND completed_at IS NULL
	`)
	if err != nil {
		slog.Warn("Failed to requeue interrupted library scans", "error", err)
	}
}

func signalLibraryScanWorker() {
	if appDB == nil || appScanner == nil {
		return
	}
	scanWorkerMu.Lock()
	defer scanWorkerMu.Unlock()
	if scanShutdown.Load() {
		return
	}
	if !libraryScanWorker.CompareAndSwap(false, true) {
		return
	}
	scanWorkerWait.Add(1)
	go func() { defer scanWorkerWait.Done(); runLibraryScanWorker() }()
}

func runLibraryScanWorker() {
	defer func() {
		libraryScanWorker.Store(false)
		if !scanShutdown.Load() && hasQueuedLibraryScanJobs() {
			signalLibraryScanWorker()
		}
	}()

	for {
		if scanShutdown.Load() {
			return
		}
		jobID, libraryID, libraryName, paths, title, ok := claimNextLibraryScanJob()
		if !ok {
			return
		}
		processLibraryScanJob(jobID, libraryID, libraryName, paths, title)
	}
}

func hasQueuedLibraryScanJobs() bool {
	var exists bool
	if err := appDB.QueryRow(`
		SELECT EXISTS(
			SELECT 1
			FROM metadata_job
			WHERE job_type = ? AND status = ?
		)
	`, "library_scan", "queued").Scan(&exists); err != nil {
		return false
	}
	return exists
}

func claimNextLibraryScanJob() (int64, int64, string, []string, string, bool) {
	for {
		var jobID int64
		var title, payloadRaw string
		err := appDB.QueryRow(`
			SELECT id, title, COALESCE(payload_json, '')
			FROM metadata_job
			WHERE job_type = ? AND status = ?
			ORDER BY created_at, id
			LIMIT 1
		`, "library_scan", "queued").Scan(&jobID, &title, &payloadRaw)
		if err == sql.ErrNoRows {
			return 0, 0, "", nil, "", false
		}
		if err != nil {
			slog.Warn("Failed to load queued library scan", "error", err)
			return 0, 0, "", nil, "", false
		}

		startedAt := time.Now().Unix()
		result, err := appDB.Exec(`
			UPDATE metadata_job
			SET status = ?, started_at = ?
			WHERE id = ? AND status = ?
		`, "running", startedAt, jobID, "queued")
		if err != nil {
			slog.Warn("Failed to claim queued library scan", "job_id", jobID, "error", err)
			return 0, 0, "", nil, "", false
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			continue
		}

		var payload struct {
			LibraryID int64    `json:"library_id"`
			Paths     []string `json:"paths"`
		}
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil || payload.LibraryID == 0 || len(payload.Paths) == 0 {
			completedAt := time.Now().Unix()
			_, _ = appDB.Exec(`
				UPDATE metadata_job
				SET status = ?, error = ?, completed_at = ?
				WHERE id = ?
			`, "failed", "Invalid library scan payload", completedAt, jobID)
			continue
		}

		var libraryName string
		if err := appDB.QueryRow(`SELECT name FROM library WHERE id = ?`, payload.LibraryID).Scan(&libraryName); err != nil {
			libraryName = fmt.Sprintf("Library %d", payload.LibraryID)
		}

		return jobID, payload.LibraryID, libraryName, payload.Paths, title, true
	}
}

func processLibraryScanJob(jobID, libraryID int64, libraryName string, paths []string, title string) {
	var payloadRaw string
	var recoveredAt sql.NullInt64
	if err := appDB.QueryRow(`SELECT COALESCE(payload_json,'{}'), recovered_at FROM metadata_job WHERE id=?`, jobID).Scan(&payloadRaw, &recoveredAt); err != nil {
		return
	}
	var options struct {
		Partial    bool  `json:"partial"`
		BookdropID int64 `json:"bookdrop_id"`
	}
	if err := json.Unmarshal([]byte(payloadRaw), &options); err != nil {
		return
	}

	markLibraryScanning(libraryID, true)
	defer markLibraryScanning(libraryID, false)

	type libraryScanJobItem struct {
		Path   string `json:"path"`
		Status string `json:"status"`
		Error  string `json:"error,omitempty"`
	}

	lastJobUpdate := time.Time{}
	scanItems := []libraryScanJobItem{}
	statusCounts := map[string]int{}
	lastRecordedItemKey := ""
	recordScanItem := func(progress scanner.ScanProgress) {
		if progress.CurrentPath == "" || progress.CurrentStatus == "" {
			return
		}
		key := progress.CurrentPath + "\x00" + progress.CurrentStatus + "\x00" + progress.CurrentError
		if key == lastRecordedItemKey {
			return
		}
		lastRecordedItemKey = key
		statusCounts[progress.CurrentStatus]++
		scanItems = append(scanItems, libraryScanJobItem{
			Path:   progress.CurrentPath,
			Status: progress.CurrentStatus,
			Error:  progress.CurrentError,
		})
	}
	buildResultPayload := func(progress scanner.ScanProgress, includeAllItems bool) []byte {
		recentItems := scanItems
		if len(recentItems) > 50 {
			recentItems = recentItems[len(recentItems)-50:]
		}
		payload := map[string]any{
			"timings":                 progress.Timings,
			"recovered_after_restart": recoveredAt.Valid,
			"library_id":              libraryID,
			"library_name":            libraryName,
			"imported_books":          progress.ImportedBooks,
			"scanned_files":           progress.ScannedFiles,
			"failed_files":            progress.FailedFiles,
			"total_files":             progress.TotalFiles,
			"current_path":            progress.CurrentPath,
			"unchanged_files":         progress.UnchangedFiles,
			"missing_files":           progress.MissingFiles,
			"changed_files":           progress.ChangedFiles,
			"relinked_files":          progress.RelinkedFiles,
			"duplicate_files":         progress.DuplicateFiles,
			"status_counts":           statusCounts,
			"recent_items":            recentItems,
			"phase":                   progress.Phase,
		}
		if includeAllItems {
			payload["items"] = scanItems
		}
		resultPayload, _ := json.Marshal(payload)
		return resultPayload
	}
	var lastProgress scanner.ScanProgress
	updateProgress := func(progress scanner.ScanProgress) {
		lastProgress = progress
		recordScanItem(progress)
		if time.Since(lastJobUpdate) < time.Second &&
			progress.ScannedFiles < progress.TotalFiles {
			return
		}
		lastJobUpdate = time.Now()
		resultPayload := buildResultPayload(progress, false)
		_, _ = appDB.Exec(`
			UPDATE metadata_job
			SET total_items = ?, completed_items = ?, failed_items = ?, result_json = ?
			WHERE id = ?
		`, progress.TotalFiles, progress.ScannedFiles, progress.FailedFiles, nullString(resultPayload), jobID)
	}

	stopReason := ""
	shouldStop := func() bool {
		var status string
		if err := appDB.QueryRow(`SELECT status FROM metadata_job WHERE id=?`, jobID).Scan(&status); err != nil {
			stopReason = "interrupted"
			return true
		}
		switch status {
		case "cancelling":
			stopReason = "cancelled"
			return true
		case "pausing":
			stopReason = "paused"
			return true
		}
		if scanShutdown.Load() {
			stopReason = "interrupted"
			return true
		}
		return false
	}
	imported, err := appScanner.ScanLibraryWithOptions(libraryID, paths, updateProgress, shouldStop, scanner.ScanOptions{JobID: jobID, Reconcile: !options.Partial})
	// A stop may occur inside the progress throttle interval. Persist the final
	// counters before recording its state, even when the last file was not final.
	lastJobUpdate = time.Time{}
	updateProgress(lastProgress)

	completedAt := time.Now().Unix()
	if err == scanner.ErrScanCancelled && stopReason != "cancelled" {
		lastProgress.Phase = stopReason
		resultPayload := buildResultPayload(lastProgress, true)
		status := "paused"
		if stopReason == "interrupted" {
			status = "queued"
		}
		_, _ = appDB.Exec(`UPDATE metadata_job SET status=CASE WHEN status='cancelling' THEN 'cancelled' WHEN status='pausing' THEN 'paused' ELSE ? END,result_json=?,completed_at=CASE WHEN status='cancelling' THEN ? ELSE NULL END, recovered_at=CASE WHEN ?='queued' THEN strftime('%s','now') ELSE recovered_at END WHERE id=?`, status, nullString(resultPayload), time.Now().Unix(), status, jobID)
		return
	}
	if err == scanner.ErrScanCancelled {
		resultPayload := buildResultPayload(lastProgress, true)
		_, _ = appDB.Exec(`
			UPDATE metadata_job
			SET status = ?, result_json = ?, completed_at = ?
			WHERE id = ?
		`, "cancelled", nullString(resultPayload), completedAt, jobID)
		createAdminNotification(
			"library_scan_cancelled",
			title,
			fmt.Sprintf("%s scan was cancelled.", libraryName),
			"/settings?tab=jobs",
		)
		recordAppLog("info", "library", "Library scan cancelled", map[string]any{
			"job_id":     jobID,
			"library_id": libraryID,
			"imported":   imported,
		})
		return
	}
	if err != nil {
		resultPayload := buildResultPayload(lastProgress, true)
		_, _ = appDB.Exec(`
			UPDATE metadata_job
			SET status = ?, result_json = ?, error = ?, completed_at = ?
			WHERE id = ?
		`, "failed", nullString(resultPayload), err.Error(), completedAt, jobID)
		recordAppLog("error", "library", "Library scan failed", map[string]any{
			"job_id":     jobID,
			"library_id": libraryID,
			"error":      err.Error(),
		})
		createAdminNotification(
			"library_scan_failed",
			"Library scan failed",
			fmt.Sprintf("%s (ID %d) scan failed: %s", libraryName, libraryID, err.Error()),
			"/settings?tab=jobs",
		)
		return
	}

	if options.BookdropID > 0 {
		_, _ = appDB.Exec(`UPDATE bookdrop_file SET status='imported' WHERE id=?`, options.BookdropID)
	}

	resultPayload := buildResultPayload(lastProgress, true)
	_, _ = appDB.Exec(`
		UPDATE metadata_job
		SET status = CASE WHEN rescan_requested=1 THEN 'queued' ELSE ? END, result_json = ?, completed_at = CASE WHEN rescan_requested=1 THEN NULL ELSE ? END, rescan_requested=0
		WHERE id = ?
	`, "completed", nullString(resultPayload), completedAt, jobID)
	var finalStatus string
	if err := appDB.QueryRow(`SELECT status FROM metadata_job WHERE id=?`, jobID).Scan(&finalStatus); err != nil || finalStatus != "completed" {
		return
	}

	createAdminNotification(
		"library_scan_completed",
		title,
		fmt.Sprintf("%s scan finished: %d new books imported.", libraryName, imported),
		"/settings?tab=jobs",
	)
	recordAppLog("info", "library", "Library scan completed", map[string]any{
		"job_id":     jobID,
		"library_id": libraryID,
		"imported":   imported,
	})
}

func createLibraryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	if current == nil {
		errorResponse(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	var req struct {
		Name                   string   `json:"name"`
		Icon                   string   `json:"icon"`
		ExcludeFromSuggestions bool     `json:"exclude_from_suggestions"`
		ComicSpreadFallback    string   `json:"comic_spread_fallback"`
		AudioDefaultCategory   string   `json:"audio_default_category"`
		MediaScope             string   `json:"media_scope"`
		Paths                  []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		errorResponse(w, http.StatusBadRequest, "Invalid request: name is required")
		return
	}

	libraryID, err := getFirstAvailableLibraryID(appDB)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to find available ID")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start transaction")
		return
	}
	defer tx.Rollback()

	comicSpreadFallback := coverprefs.NormalizeComicSpreadFallback(req.ComicSpreadFallback, true)
	if !validAudioCategory(req.AudioDefaultCategory) {
		req.AudioDefaultCategory = "audiobook"
	}
	req.MediaScope = normalizeLibraryMediaScope(req.MediaScope)
	var nextSortOrder int64
	_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) + 1 FROM library WHERE owner_user_id = ?`, current.ID).Scan(&nextSortOrder)
	result, err := tx.Exec(`INSERT INTO library (id, name, icon, owner_user_id, exclude_from_suggestions, comic_spread_fallback, audio_default_category, media_scope, sort_order) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, libraryID, req.Name, req.Icon, current.ID, boolToInt(req.ExcludeFromSuggestions), comicSpreadFallback, req.AudioDefaultCategory, req.MediaScope, nextSortOrder)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to create library")
		return
	}

	_ = result

	for _, path := range req.Paths {
		_, err = tx.Exec(`INSERT INTO library_path (library_id, path) VALUES (?, ?)`, libraryID, path)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to add path")
			return
		}
	}

	if err = tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit transaction")
		return
	}

	scanJobID, scanQueued, scanExisting, scanErr := queueLibraryScan(libraryID, req.Paths)
	if scanErr != nil {
		slog.Warn("Failed to queue initial library scan", "libraryID", libraryID, "error", scanErr)
	}

	jsonResponse(w, http.StatusCreated, map[string]interface{}{
		"id":                       libraryID,
		"name":                     req.Name,
		"icon":                     req.Icon,
		"exclude_from_suggestions": req.ExcludeFromSuggestions,
		"comic_spread_fallback":    comicSpreadFallback,
		"audio_default_category":   req.AudioDefaultCategory,
		"media_scope":              req.MediaScope,
		"paths":                    req.Paths,
		"scan_job_id":              scanJobID,
		"scan_queued":              scanQueued,
		"scan_existing":            scanExisting,
	})
}

func updateLibraryOrderHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	if current == nil {
		errorResponse(w, http.StatusUnauthorized, "Authentication required")
		return
	}

	var req struct {
		LibraryIDs []int64 `json:"library_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.LibraryIDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid library order")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start transaction")
		return
	}
	defer tx.Rollback()

	for index, id := range req.LibraryIDs {
		result, err := tx.Exec(`UPDATE library SET sort_order = ? WHERE id = ? AND owner_user_id = ?`, index+1, id, current.ID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to update library order")
			return
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save library order")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func updateLibraryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	libraryID := chi.URLParam(r, "libraryID")
	if !userCanAccessAllData(current) {
		var exists bool
		if err := appDB.QueryRow(`SELECT EXISTS(SELECT 1 FROM library WHERE id = ? AND owner_user_id = ?)`, libraryID, current.ID).Scan(&exists); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify library ownership")
			return
		}
		if !exists {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}

	var req struct {
		Name                   string   `json:"name"`
		Icon                   string   `json:"icon"`
		ExcludeFromSuggestions bool     `json:"exclude_from_suggestions"`
		ComicSpreadFallback    string   `json:"comic_spread_fallback"`
		AudioDefaultCategory   string   `json:"audio_default_category"`
		MediaScope             string   `json:"media_scope"`
		Paths                  []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		errorResponse(w, http.StatusBadRequest, "Invalid request: name is required")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start transaction")
		return
	}
	defer tx.Rollback()

	comicSpreadFallback := coverprefs.NormalizeComicSpreadFallback(req.ComicSpreadFallback, true)
	if !validAudioCategory(req.AudioDefaultCategory) {
		req.AudioDefaultCategory = "audiobook"
	}
	if strings.TrimSpace(req.MediaScope) == "" {
		if err := tx.QueryRow(`SELECT COALESCE(media_scope, 'mixed') FROM library WHERE id = ?`, libraryID).Scan(&req.MediaScope); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to load library content type")
			return
		}
	} else {
		req.MediaScope = normalizeLibraryMediaScope(req.MediaScope)
	}
	_, err = tx.Exec(`UPDATE library SET name = ?, icon = ?, exclude_from_suggestions = ?, comic_spread_fallback = ?, audio_default_category = ?, media_scope = ? WHERE id = ?`, req.Name, req.Icon, boolToInt(req.ExcludeFromSuggestions), comicSpreadFallback, req.AudioDefaultCategory, req.MediaScope, libraryID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update library")
		return
	}

	_, err = tx.Exec(`DELETE FROM library_path WHERE library_id = ?`, libraryID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to clear paths")
		return
	}

	for _, path := range req.Paths {
		_, err = tx.Exec(`INSERT INTO library_path (library_id, path) VALUES (?, ?)`, libraryID, path)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to add path")
			return
		}
	}

	if err = tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit transaction")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func protectLibraryMetadataHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	libraryID, err := strconv.ParseInt(chi.URLParam(r, "libraryID"), 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid library ID")
		return
	}
	bookCount, err := setLibraryMetadataProtection(current, libraryID, true)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to protect library metadata")
		return
	}
	recordAppLog("info", "metadata", "Protected current library metadata", map[string]any{
		"library_id": libraryID,
		"book_count": bookCount,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"status":                      "protected",
		"metadata_protection_enabled": true,
		"protected_books":             bookCount,
	})
}

func updateLibraryMetadataProtectionHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	libraryID, err := strconv.ParseInt(chi.URLParam(r, "libraryID"), 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid library ID")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request: enabled is required")
		return
	}
	bookCount, err := setLibraryMetadataProtection(current, libraryID, *req.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		errorResponse(w, http.StatusNotFound, "Library not found")
		return
	}
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update metadata protection")
		return
	}
	recordAppLog("info", "metadata", "Updated library metadata protection", map[string]any{
		"library_id": libraryID,
		"enabled":    *req.Enabled,
		"book_count": bookCount,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"metadata_protection_enabled": *req.Enabled,
		"book_count":                  bookCount,
	})
}

func updateAllLibrariesMetadataProtectionHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request: enabled is required")
		return
	}

	query := `UPDATE library SET metadata_protection_enabled = ?`
	args := []any{boolToInt(*req.Enabled)}
	if !userCanAccessAllData(current) {
		query += ` WHERE owner_user_id = ?`
		args = append(args, current.ID)
	}
	result, err := appDB.Exec(query, args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update metadata protection")
		return
	}
	count, _ := result.RowsAffected()
	recordAppLog("info", "metadata", "Updated metadata protection for all libraries", map[string]any{
		"enabled":       *req.Enabled,
		"library_count": count,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"metadata_protection_enabled": *req.Enabled,
		"updated_libraries":           count,
	})
}

func setLibraryMetadataProtection(current *AppUser, libraryID int64, enabled bool) (int64, error) {
	query := `UPDATE library SET metadata_protection_enabled = ? WHERE id = ?`
	args := []any{boolToInt(enabled), libraryID}
	if !userCanAccessAllData(current) {
		query += ` AND owner_user_id = ?`
		args = append(args, current.ID)
	}
	result, err := appDB.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return 0, sql.ErrNoRows
	}
	var bookCount int64
	if err := appDB.QueryRow(`SELECT COUNT(*) FROM book WHERE library_id = ?`, libraryID).Scan(&bookCount); err != nil {
		return 0, err
	}
	return bookCount, nil
}

func deleteLibraryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	libraryID := chi.URLParam(r, "libraryID")
	if !userCanAccessAllData(current) {
		var exists bool
		if err := appDB.QueryRow(`SELECT EXISTS(SELECT 1 FROM library WHERE id = ? AND owner_user_id = ?)`, libraryID, current.ID).Scan(&exists); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify library ownership")
			return
		}
		if !exists {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start transaction")
		return
	}
	defer tx.Rollback()

	// First get all book IDs for this library so we can clean up related data
	rows, err := tx.Query(`SELECT id FROM book WHERE library_id = ?`, libraryID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch books")
		return
	}

	var bookIDs []int64
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err == nil {
			bookIDs = append(bookIDs, bookID)
		}
	}
	rows.Close()

	// Delete all books and associated foreign-key dependents for this library
	coverPaths := make([]string, 0, len(bookIDs))
	for _, bookID := range bookIDs {
		coverPath, err := deleteBookInTx(tx, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to delete library books")
			return
		}
		if coverPath != "" {
			coverPaths = append(coverPaths, coverPath)
		}
	}

	// Delete library paths
	_, err = tx.Exec(`DELETE FROM library_path WHERE library_id = ?`, libraryID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to delete paths")
		return
	}

	// Delete the library itself
	_, err = tx.Exec(`DELETE FROM library WHERE id = ? AND owner_user_id = ?`, libraryID, current.ID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to delete library")
		return
	}

	if err = tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit transaction")
		return
	}

	for _, coverPath := range coverPaths {
		_ = os.Remove(coverPath)
	}

	w.WriteHeader(http.StatusNoContent)
}

func scanLibraryHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	libraryIDStr := chi.URLParam(r, "libraryID")
	libraryID, err := strconv.ParseInt(libraryIDStr, 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid library ID")
		return
	}
	if !userCanAccessAllData(current) {
		var exists bool
		if err := appDB.QueryRow(`SELECT EXISTS(SELECT 1 FROM library WHERE id = ? AND owner_user_id = ?)`, libraryID, current.ID).Scan(&exists); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify library ownership")
			return
		}
		if !exists {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}

	var paths []string
	rows, err := appDB.Query(`SELECT path FROM library_path WHERE library_id = ?`, libraryID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch library paths")
		return
	}
	defer rows.Close()

	for rows.Next() {
		var path string
		rows.Scan(&path)
		paths = append(paths, path)
	}

	if len(paths) == 0 {
		errorResponse(w, http.StatusBadRequest, "No paths configured for this library")
		return
	}

	jobID, queued, existing, err := queueLibraryScan(libraryID, paths)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to create scan job")
		return
	}
	if !queued {
		jsonResponse(w, http.StatusAccepted, map[string]any{
			"status":   "scanning",
			"job_id":   jobID,
			"existing": existing,
		})
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{
		"status": "scanning",
		"job_id": jobID,
	})
}

func getDirectoriesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	requested := r.URL.Query().Get("path")
	type DirectoryEntry struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Path string `json:"path"`
	}
	roots, _, err := approvedFolderRoots(r)
	if err != nil {
		errorResponse(w, 500, "Failed to load approved directories")
		return
	}
	result := []DirectoryEntry{}
	if requested == "" || requested == "/" {
		for _, root := range roots {
			result = append(result, DirectoryEntry{root.Name, "directory", root.Path})
		}
		jsonResponse(w, 200, result)
		return
	}
	// Match boundaries, never raw prefixes such as /books-private for /books.
	for _, root := range roots {
		if !folderbrowse.Within(root.Path, requested) {
			continue
		}
		rel, err := filepath.Rel(root.Path, requested)
		if err != nil {
			continue
		}
		entries, _, _, err := folderbrowse.List(r.Context(), root, filepath.ToSlash(rel), false, true)
		if err != nil {
			folderError(w, err)
			return
		}
		parent := "/"
		if rel != "." {
			parent = filepath.Join(root.Path, filepath.Dir(rel))
		}
		result = append(result, DirectoryEntry{"..", "directory", parent})
		for _, entry := range entries {
			result = append(result, DirectoryEntry{entry.Name, "directory", filepath.Join(root.Path, filepath.FromSlash(entry.Path))})
		}
		jsonResponse(w, 200, result)
		return
	}
	errorResponse(w, 403, "Access denied to this directory")
}

// searchBooksHandler combines FTS5 token matching with typo-tolerant scoring.
func searchBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	query := r.URL.Query().Get("q")
	libraryID := r.URL.Query().Get("library_id")

	limit := searchDefaultPageLimit
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if parsedLimit, err := strconv.Atoi(limitStr); err == nil && parsedLimit > 0 {
			limit = parsedLimit
		}
	}

	offset := 0
	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		if parsedOffset, err := strconv.Atoi(offsetStr); err == nil && parsedOffset >= 0 {
			offset = parsedOffset
		}
	}
	offset, limit = normalizeSearchPagination(offset, limit)

	if strings.TrimSpace(query) == "" {
		jsonResponse(w, http.StatusOK, SearchResultsPage{
			Results: []SearchResult{},
			Offset:  offset,
			Limit:   limit,
		})
		return
	}

	filters := BookSearchFilters{
		Author:          searchQueryValues(r, "author", false),
		Series:          searchQueryValues(r, "series", false),
		Genre:           searchQueryValues(r, "genre", false),
		Tags:            searchQueryValues(r, "tags", false),
		Status:          searchQueryValues(r, "status", false),
		Format:          searchQueryValues(r, "format", false),
		Publisher:       searchQueryValues(r, "publisher", false),
		Language:        searchQueryValues(r, "language", false),
		FilterMode:      r.URL.Query().Get("filter_mode"),
		ValueFilterMode: r.URL.Query().Get("value_filter_mode"),
		Sort:            r.URL.Query().Get("sort"),
		SortDir:         r.URL.Query().Get("sort_dir"),
	}
	results, err := searchBooks(query, libraryID, current, filters, offset, limit)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Search failed")
		return
	}

	jsonResponse(w, http.StatusOK, results)
}

func searchQueryValues(r *http.Request, key string, splitComma bool) []string {
	values := r.URL.Query()[key]
	if len(values) == 0 {
		values = []string{r.URL.Query().Get(key)}
	}
	cleaned := []string{}
	for _, raw := range values {
		if splitComma {
			for _, value := range strings.Split(raw, ",") {
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					cleaned = append(cleaned, trimmed)
				}
			}
			continue
		}
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return cleaned
}

type metadataOption struct {
	Name      string `json:"name"`
	Value     string `json:"value,omitempty"`
	BookCount int64  `json:"book_count"`
}

type authorMetadataOption struct {
	name      string
	value     string
	bookCount int64
}

func addAuthorMetadataOption(counts map[string]*authorMetadataOption, seenInRow map[string]bool, rawAuthor string, bookCount int64) {
	value := strings.TrimSpace(rawAuthor)
	if value == "" {
		return
	}
	key := authorMetadataOptionKey(value)
	if seenInRow[key] {
		return
	}
	seenInRow[key] = true

	if existing, ok := counts[key]; ok {
		existing.bookCount += bookCount
		return
	}

	counts[key] = &authorMetadataOption{
		name:      canonicalAuthorOptionName(value),
		value:     value,
		bookCount: bookCount,
	}
}

func sortedAuthorMetadataOptions(counts map[string]*authorMetadataOption) []metadataOption {
	items := make([]metadataOption, 0, len(counts))
	for _, item := range counts {
		if strings.TrimSpace(item.name) == "" || strings.TrimSpace(item.value) == "" {
			continue
		}
		items = append(items, metadataOption{
			Name:      item.name,
			Value:     item.value,
			BookCount: item.bookCount,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].BookCount == items[j].BookCount {
			return items[i].Name < items[j].Name
		}
		return items[i].BookCount > items[j].BookCount
	})
	return items
}

func sortedMetadataOptions(counts map[string]int64) []metadataOption {
	items := make([]metadataOption, 0, len(counts))
	for name, count := range counts {
		if strings.TrimSpace(name) == "" {
			continue
		}
		items = append(items, metadataOption{Name: name, BookCount: count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].BookCount == items[j].BookCount {
			return items[i].Name < items[j].Name
		}
		return items[i].BookCount > items[j].BookCount
	})
	return items
}

func getJSONMetadataOptions(column string, hierarchical bool, current *AppUser) ([]metadataOption, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT bm.%s, COUNT(*) as book_count
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE %s AND `+bookCatalogAudioVisibilitySQL+` AND bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != ''
		GROUP BY bm.%s
	`, column, ownerClause, column, column, column, column), ownerArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	authorCounts := make(map[string]*authorMetadataOption)
	for rows.Next() {
		var jsonStr string
		var bookCount int64
		if err := rows.Scan(&jsonStr, &bookCount); err != nil {
			continue
		}

		var values []string
		if err := json.Unmarshal([]byte(jsonStr), &values); err != nil {
			continue
		}

		prefixesInRow := make(map[string]bool)
		for _, value := range values {
			if !hierarchical && column == "authors" {
				addAuthorMetadataOption(authorCounts, prefixesInRow, value, bookCount)
				continue
			}

			parts := strings.Split(value, ".")
			for i := range parts {
				prefix := strings.TrimSpace(strings.Join(parts[:i+1], "."))
				if prefix == "" || prefixesInRow[prefix] {
					continue
				}
				prefixesInRow[prefix] = true
				counts[prefix] += bookCount
			}
		}
	}

	if !hierarchical && column == "authors" {
		return sortedAuthorMetadataOptions(authorCounts), rows.Err()
	}
	return sortedMetadataOptions(counts), rows.Err()
}

func getCombinedJSONMetadataOptions(primaryColumn string, legacyColumn string, hierarchical bool, current *AppUser) ([]metadataOption, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT COALESCE(bm.%s, '[]'), COALESCE(bm.%s, '[]')
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE %s
		  AND ((bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != '')
		    OR (bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != ''))
	`, primaryColumn, legacyColumn, ownerClause, primaryColumn, primaryColumn, primaryColumn, legacyColumn, legacyColumn, legacyColumn), ownerArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var primaryJSON string
		var legacyJSON string
		if err := rows.Scan(&primaryJSON, &legacyJSON); err != nil {
			continue
		}

		prefixesInRow := make(map[string]bool)
		for _, value := range mergeMetadataTagLists(parseMetadataJSONList(primaryJSON), parseMetadataJSONList(legacyJSON)) {
			if !hierarchical {
				value = strings.TrimSpace(value)
				if value != "" && !prefixesInRow[value] {
					prefixesInRow[value] = true
					counts[value]++
				}
				continue
			}

			parts := strings.Split(value, ".")
			for i := range parts {
				prefix := strings.TrimSpace(strings.Join(parts[:i+1], "."))
				if prefix == "" || prefixesInRow[prefix] {
					continue
				}
				prefixesInRow[prefix] = true
				counts[prefix]++
			}
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func getScalarMetadataOptions(column string, current *AppUser) ([]metadataOption, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT bm.%s, COUNT(*) as book_count
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE %s AND `+bookCatalogAudioVisibilitySQL+` AND bm.%s IS NOT NULL AND bm.%s != ''
		GROUP BY bm.%s
	`, column, ownerClause, column, column, column), ownerArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var name string
		var bookCount int64
		if err := rows.Scan(&name, &bookCount); err != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if name != "" {
			counts[name] += bookCount
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func getFormatMetadataOptions(current *AppUser) ([]metadataOption, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(`
		SELECT LOWER(bf.format), COUNT(DISTINCT bf.book_id) as book_count
		FROM book_file bf
		JOIN book b ON bf.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND bf.missing_at IS NULL AND bf.format IS NOT NULL AND bf.format != ''
		GROUP BY LOWER(bf.format)
	`, ownerArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var name string
		var bookCount int64
		if err := rows.Scan(&name, &bookCount); err != nil {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "" {
			counts[name] += bookCount
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func buildScopedBookIDSubquery(r *http.Request, current *AppUser) (string, []interface{}) {
	listQuery := buildBookListQuery(r, current)
	return "SELECT DISTINCT b.id " + listQuery.baseQuery, listQuery.args
}

func getJSONMetadataOptionsForScope(column string, hierarchical bool, scopedBookIDsSQL string, scopedArgs []interface{}) ([]metadataOption, error) {
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT bm.%s, COUNT(*) as book_count
		FROM book_metadata bm
		JOIN (%s) scoped_books ON scoped_books.id = bm.book_id
		WHERE bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != ''
		GROUP BY bm.%s
	`, column, scopedBookIDsSQL, column, column, column, column), scopedArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	authorCounts := make(map[string]*authorMetadataOption)
	for rows.Next() {
		var jsonStr string
		var bookCount int64
		if err := rows.Scan(&jsonStr, &bookCount); err != nil {
			continue
		}

		var values []string
		if err := json.Unmarshal([]byte(jsonStr), &values); err != nil {
			continue
		}

		prefixesInRow := make(map[string]bool)
		for _, value := range values {
			if !hierarchical && column == "authors" {
				addAuthorMetadataOption(authorCounts, prefixesInRow, value, bookCount)
				continue
			}

			parts := strings.Split(value, ".")
			for i := range parts {
				prefix := strings.TrimSpace(strings.Join(parts[:i+1], "."))
				if prefix == "" || prefixesInRow[prefix] {
					continue
				}
				prefixesInRow[prefix] = true
				counts[prefix] += bookCount
			}
		}
	}

	if !hierarchical && column == "authors" {
		return sortedAuthorMetadataOptions(authorCounts), rows.Err()
	}
	return sortedMetadataOptions(counts), rows.Err()
}

func getCombinedJSONMetadataOptionsForScope(primaryColumn string, legacyColumn string, hierarchical bool, scopedBookIDsSQL string, scopedArgs []interface{}) ([]metadataOption, error) {
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT COALESCE(bm.%s, '[]'), COALESCE(bm.%s, '[]')
		FROM book_metadata bm
		JOIN (%s) scoped_books ON scoped_books.id = bm.book_id
		WHERE (bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != '')
		   OR (bm.%s IS NOT NULL AND bm.%s != '[]' AND bm.%s != '')
	`, primaryColumn, legacyColumn, scopedBookIDsSQL, primaryColumn, primaryColumn, primaryColumn, legacyColumn, legacyColumn, legacyColumn), scopedArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var primaryJSON string
		var legacyJSON string
		if err := rows.Scan(&primaryJSON, &legacyJSON); err != nil {
			continue
		}

		prefixesInRow := make(map[string]bool)
		for _, value := range mergeMetadataTagLists(parseMetadataJSONList(primaryJSON), parseMetadataJSONList(legacyJSON)) {
			if !hierarchical {
				value = strings.TrimSpace(value)
				if value != "" && !prefixesInRow[value] {
					prefixesInRow[value] = true
					counts[value]++
				}
				continue
			}

			parts := strings.Split(value, ".")
			for i := range parts {
				prefix := strings.TrimSpace(strings.Join(parts[:i+1], "."))
				if prefix == "" || prefixesInRow[prefix] {
					continue
				}
				prefixesInRow[prefix] = true
				counts[prefix]++
			}
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func getScalarMetadataOptionsForScope(column string, scopedBookIDsSQL string, scopedArgs []interface{}) ([]metadataOption, error) {
	rows, err := appDB.Query(fmt.Sprintf(`
		SELECT bm.%s, COUNT(*) as book_count
		FROM book_metadata bm
		JOIN (%s) scoped_books ON scoped_books.id = bm.book_id
		WHERE bm.%s IS NOT NULL AND bm.%s != ''
		GROUP BY bm.%s
	`, column, scopedBookIDsSQL, column, column, column), scopedArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var name string
		var bookCount int64
		if err := rows.Scan(&name, &bookCount); err != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if name != "" {
			counts[name] += bookCount
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func getFormatMetadataOptionsForScope(scopedBookIDsSQL string, scopedArgs []interface{}) ([]metadataOption, error) {
	rows, err := appDB.Query(`
		SELECT LOWER(bf.format), COUNT(DISTINCT bf.book_id) as book_count
		FROM book_file bf
		JOIN (`+scopedBookIDsSQL+`) scoped_books ON scoped_books.id = bf.book_id
		WHERE bf.missing_at IS NULL AND bf.format IS NOT NULL AND bf.format != ''
		GROUP BY LOWER(bf.format)
	`, scopedArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var name string
		var bookCount int64
		if err := rows.Scan(&name, &bookCount); err != nil {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "" {
			counts[name] += bookCount
		}
	}

	return sortedMetadataOptions(counts), rows.Err()
}

func getFilterOptionsHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	scopedBookIDsSQL, scopedArgs := buildScopedBookIDSubquery(r, current)

	authors, err := getJSONMetadataOptionsForScope("authors", false, scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch authors")
		return
	}
	series, err := getScalarMetadataOptionsForScope("series", scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch series")
		return
	}
	genres, err := getJSONMetadataOptionsForScope("genres", true, scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch genres")
		return
	}
	tags, err := getCombinedJSONMetadataOptionsForScope("tags", "genres", true, scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch tags")
		return
	}
	publishers, err := getScalarMetadataOptionsForScope("publisher", scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch publishers")
		return
	}
	languages, err := getScalarMetadataOptionsForScope("language", scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch languages")
		return
	}
	formats, err := getFormatMetadataOptionsForScope(scopedBookIDsSQL, scopedArgs)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch formats")
		return
	}

	jsonResponse(w, http.StatusOK, map[string][]metadataOption{
		"authors":    authors,
		"series":     series,
		"genres":     genres,
		"tags":       tags,
		"formats":    formats,
		"publishers": publishers,
		"languages":  languages,
	})
}

// Authors and Series handlers
func getAuthorsHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	authors, err := getJSONMetadataOptions("authors", false, current)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch authors")
		return
	}
	jsonResponse(w, http.StatusOK, authors)
}

func getSeriesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	series, err := getScalarMetadataOptions("series", current)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch series")
		return
	}
	jsonResponse(w, http.StatusOK, series)
}

// getMetadataSuggestionsHandler returns distinct values for autocomplete
func getMetadataSuggestionsHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	field := r.URL.Query().Get("field")
	if field == "" {
		errorResponse(w, http.StatusBadRequest, "field parameter is required")
		return
	}

	var query string
	var args []interface{}
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	switch field {
	case "genres":
		query = `
			SELECT DISTINCT bm.genres
			FROM book_metadata bm
			JOIN book b ON b.id = bm.book_id
			JOIN library l ON l.id = b.library_id
			WHERE bm.genres IS NOT NULL AND bm.genres != '[]' AND bm.genres != ''
			  AND ` + ownerClause
		args = append(args, ownerArgs...)
	case "tags":
		query = `
			SELECT bm.tags
			FROM book_metadata bm
			JOIN book b ON b.id = bm.book_id
			JOIN library l ON l.id = b.library_id
			WHERE bm.tags IS NOT NULL AND bm.tags != '[]' AND bm.tags != ''
			  AND ` + ownerClause + `
			UNION ALL
			SELECT bm.genres
			FROM book_metadata bm
			JOIN book b ON b.id = bm.book_id
			JOIN library l ON l.id = b.library_id
			WHERE bm.genres IS NOT NULL AND bm.genres != '[]' AND bm.genres != ''
			  AND ` + ownerClause + `
		`
		args = append(args, ownerArgs...)
		args = append(args, ownerArgs...)
	default:
		errorResponse(w, http.StatusBadRequest, "Invalid field. Use 'genres' or 'tags'")
		return
	}

	rows, err := appDB.Query(query, args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch suggestions")
		return
	}
	defer rows.Close()

	suggestions := make(map[string]bool)
	for rows.Next() {
		var jsonStr string
		if err := rows.Scan(&jsonStr); err != nil {
			continue
		}

		var items []string
		if err := json.Unmarshal([]byte(jsonStr), &items); err != nil {
			continue
		}

		for _, item := range items {
			if item != "" {
				suggestions[item] = true
			}
		}
	}

	result := make([]string, 0, len(suggestions))
	for item := range suggestions {
		result = append(result, item)
	}
	sort.Strings(result)

	jsonResponse(w, http.StatusOK, result)
}

// Settings handlers
func loadReaderSettingsResponse() map[string]interface{} {
	readerSettings := map[string]interface{}{
		"keepScreenOnWhileReading": true,
		"keepScreenOnWhileAppOpen": false,
		"readerTheme":              "catppuccin",
		"showCurrentSection":       true,
		"settingsUpdatedAt":        int64(0),
		"epub": map[string]interface{}{
			"fontFamily":     "serif",
			"fontSize":       16,
			"lineHeight":     1.5,
			"margin":         20,
			"textAlign":      "justify",
			"theme":          "catppuccin",
			"flow":           "scrolled",
			"continuousMode": true,
		},
		"pdf": map[string]interface{}{
			"pageFit":         "auto",
			"zoomLevel":       100,
			"scrollDirection": "vertical",
			"scrollMode":      "continuous-vertical",
		},
		"cbx": map[string]interface{}{
			"readerMode": "single",
			"direction":  "ltr",
		},
		"audio": map[string]interface{}{
			"playbackSpeed": 1.0,
			"autoAdvance":   false,
		},
		"speedReader": map[string]interface{}{
			"theme": "catppuccin",
		},
	}

	var storedReaderSettings string
	if err := appDB.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, "reader_settings").Scan(&storedReaderSettings); err == nil && strings.TrimSpace(storedReaderSettings) != "" {
		var stored map[string]interface{}
		if err := json.Unmarshal([]byte(storedReaderSettings), &stored); err == nil {
			readerSettings = stored
		}
	}

	return readerSettings
}

func getReaderSettingsHandler(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"reader": loadReaderSettingsResponse(),
	})
}

func getSettingsHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionViewAdmin) && !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	ownerClause, ownerArgs := userOwnershipClause(current, "l")

	// Fetch libraries from DB
	rows, err := appDB.Query(`
		SELECT l.id, l.name, COALESCE(l.icon, '') as icon,
		       COALESCE(l.exclude_from_suggestions, 0) as exclude_from_suggestions,
		       COALESCE(l.comic_spread_fallback, 'inherit') as comic_spread_fallback,
		       COALESCE(l.metadata_protection_enabled, 0) as metadata_protection_enabled,
		       COUNT(DISTINCT CASE WHEN bf.id IS NOT NULL THEN b.id END) as book_count
		FROM library l
		LEFT JOIN book b ON l.id = b.library_id
		LEFT JOIN book_file bf ON bf.book_id = b.id AND bf.missing_at IS NULL
		WHERE `+ownerClause+`
		GROUP BY l.id, l.name, l.icon, l.exclude_from_suggestions, l.comic_spread_fallback,
		         l.metadata_protection_enabled
		ORDER BY l.name
	`, ownerArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch libraries")
		return
	}
	defer rows.Close()

	type LibraryResponse struct {
		ID                     int64    `json:"id"`
		Name                   string   `json:"name"`
		Icon                   string   `json:"icon"`
		ExcludeFromSuggestions bool     `json:"exclude_from_suggestions"`
		ComicSpreadFallback    string   `json:"comic_spread_fallback"`
		MetadataProtection     bool     `json:"metadata_protection_enabled"`
		BookCount              int64    `json:"book_count"`
		Paths                  []string `json:"paths"`
		IsImporting            bool     `json:"is_importing"`
	}

	libraries := []LibraryResponse{}
	for rows.Next() {
		var lib LibraryResponse
		var excludeFromSuggestions int
		var metadataProtection int
		if err := rows.Scan(
			&lib.ID,
			&lib.Name,
			&lib.Icon,
			&excludeFromSuggestions,
			&lib.ComicSpreadFallback,
			&metadataProtection,
			&lib.BookCount,
		); err != nil {
			continue
		}
		lib.ExcludeFromSuggestions = excludeFromSuggestions == 1
		lib.MetadataProtection = metadataProtection == 1

		// Fetch paths
		paths := []string{}
		pathRows, pathErr := appDB.Query("SELECT path FROM library_path WHERE library_id = ?", lib.ID)
		if pathErr != nil {
			slog.Warn("Failed to fetch library paths for settings", "library_id", lib.ID, "error", pathErr)
			lib.IsImporting = isLibraryScanning(lib.ID)
			lib.Paths = paths
			libraries = append(libraries, lib)
			continue
		}
		for pathRows.Next() {
			var path string
			if err := pathRows.Scan(&path); err == nil {
				paths = append(paths, path)
			}
		}
		pathRows.Close()

		lib.IsImporting = isLibraryScanning(lib.ID)
		lib.Paths = paths
		libraries = append(libraries, lib)
	}
	if err := rows.Err(); err != nil {
		slog.Warn("Settings library rows ended with error", "error", err)
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"libraries":   libraries,
		"bookdrop":    appConfig.Bookdrop,
		"metadata":    appConfig.Metadata,
		"reader":      loadReaderSettingsResponse(),
		"book_covers": loadBookCoverSettingsResponse(),
		"opds":        loadOPDSSettingsResponse(),
	})
}

func updateReaderSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reader map[string]interface{} `json:"reader"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	// For now, we'll store settings in memory or we could save to database
	data, err := json.Marshal(req.Reader)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid reader settings")
		return
	}

	if _, err := appDB.Exec(`
		INSERT OR REPLACE INTO app_settings (key, value) VALUES (?, ?)
	`, "reader_settings", string(data)); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save reader settings")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func isForbiddenSystemDir(path string) bool {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return true
	}
	forbidden := []string{"/etc", "/proc", "/sys", "/dev", "/bin", "/sbin", "/usr", "/lib", "/lib64", "/root", "/boot", "/run", "/var", "/app"}
	if appConfig != nil && strings.TrimSpace(appConfig.Server.DataPath) != "" {
		forbidden = append(forbidden, filepath.Clean(appConfig.Server.DataPath))
	}
	for _, dir := range forbidden {
		if cleaned == dir || strings.HasPrefix(cleaned, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func updateBookdropHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	path := filepath.Clean(strings.TrimSpace(req.Path))
	if path == "" || path == "." || isForbiddenSystemDir(path) {
		errorResponse(w, http.StatusBadRequest, "Invalid bookdrop directory path")
		return
	}

	if err := os.MkdirAll(path, 0755); err != nil {
		errorResponse(w, http.StatusBadRequest, "Failed to create bookdrop directory")
		return
	}

	taskSettingsMu.Lock()
	previousPath := appConfig.Bookdrop.Path
	appConfig.Bookdrop.Path = path
	err := config.UpdateBookdropPath(path)
	if err != nil {
		appConfig.Bookdrop.Path = previousPath
		taskSettingsMu.Unlock()
		slog.Error("Failed to persist bookdrop path", "path", path, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to save bookdrop path")
		return
	}
	bookdropCfg := appConfig.Bookdrop
	taskSettingsMu.Unlock()

	jsonResponse(w, http.StatusOK, map[string]any{
		"bookdrop": bookdropCfg,
	})
}

// getCbxPageCountHandler returns the total page count for a CBX archive
func getCbxPageCountHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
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

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	count, err := countCbxPages(filePath, format)
	if err != nil {
		jsonResponse(w, http.StatusUnprocessableEntity, map[string]string{"code": "document_unreadable", "error": "This comic archive could not be read. It may be damaged, password protected, or unsupported."})
		return
	}

	jsonResponse(w, http.StatusOK, map[string]int{"pages": count})
}

// getPdfPageCountHandler returns the total page count for a PDF using the local file.
func getPdfPageCountHandler(w http.ResponseWriter, r *http.Request) {
	bookID := chi.URLParam(r, "bookID")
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

	filePath, format, err := selectBookFileForRequest(r, bookIDInt, requestedFormat)
	if err != nil || (requestedFormat == "" && format != "pdf") {
		err = appDB.QueryRow(`
			SELECT path, format FROM book_file
			WHERE book_id = ? AND missing_at IS NULL AND format = 'pdf'
			ORDER BY id
			LIMIT 1
		`, bookIDInt).Scan(&filePath, &format)
	}
	if err != nil {
		errorResponse(w, http.StatusNotFound, "PDF file not found")
		return
	}
	if format != "pdf" {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf("Format '%s' is not supported for PDF reading.", format))
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	if !requireAvailableFile(w, filePath) {
		return
	}
	count, err := countPdfPages(filePath)
	if err != nil {
		jsonResponse(w, http.StatusUnprocessableEntity, map[string]string{"code": "document_unreadable", "error": "This PDF could not be read. It may be damaged, password protected, or unsupported."})
		return
	}

	if count > 0 {
		tx, txErr := appDB.Begin()
		if txErr == nil {
			defer tx.Rollback()
			currentMetadata, exists, loadErr := metaprotection.LoadSnapshot(tx, bookIDInt)
			libraryProtected := false
			if loadErr == nil && exists {
				libraryProtected, loadErr = metaprotection.LibraryProtectionEnabled(tx, bookIDInt)
			}
			if loadErr == nil && exists && !libraryProtected &&
				currentMetadata.PageCount == 0 &&
				!metaprotection.ParseLocked(currentMetadata.LockedFields)[metaprotection.FieldPageCount] {
				if revisionErr := metaprotection.RecordRevision(
					tx,
					currentMetadata,
					[]string{metaprotection.FieldPageCount},
					"pdf_page_count",
					0,
				); revisionErr == nil {
					_, txErr = tx.Exec(`
						UPDATE book_metadata
						SET page_count = ?, metadata_updated_at = ?
						WHERE book_id = ? AND COALESCE(page_count, 0) = 0
					`, count, time.Now().Unix(), bookIDInt)
				} else {
					txErr = revisionErr
				}
			}
			if txErr == nil {
				_ = tx.Commit()
			}
		}
	}

	jsonResponse(w, http.StatusOK, map[string]int{"pages": count})
}

// BookDrop handlers
func getBookdropFilesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	rows, err := appDB.Query(`
		SELECT id, filename, path, status, COALESCE(error, '') as error, added_at
		FROM bookdrop_file
		WHERE status = 'pending'
		ORDER BY added_at
	`)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch bookdrop files")
		return
	}
	defer rows.Close()

	type BookdropFile struct {
		ID       int64  `json:"id"`
		Filename string `json:"filename"`
		Path     string `json:"path"`
		Status   string `json:"status"`
		Error    string `json:"error"`
		AddedAt  int64  `json:"added_at"`
	}

	files := []BookdropFile{}
	for rows.Next() {
		var f BookdropFile
		if err := rows.Scan(&f.ID, &f.Filename, &f.Path, &f.Status, &f.Error, &f.AddedAt); err != nil {
			continue
		}
		files = append(files, f)
	}

	jsonResponse(w, http.StatusOK, files)
}

func importBookdropFileHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	fileID := chi.URLParam(r, "id")

	var filePath, filename string
	err := appDB.QueryRow("SELECT path, filename FROM bookdrop_file WHERE id = ?", fileID).Scan(&filePath, &filename)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "BookDrop file not found")
		return
	}

	bookdropID, parseErr := strconv.ParseInt(fileID, 10, 64)
	if parseErr != nil {
		errorResponse(w, 400, "Invalid BookDrop ID")
		return
	}
	var request struct {
		LibraryID int64 `json:"library_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&request)
	}
	if request.LibraryID == 0 {
		_ = appDB.QueryRow(`SELECT id FROM library ORDER BY sort_order,id LIMIT 1`).Scan(&request.LibraryID)
	}
	var exists bool
	if err := appDB.QueryRow(`SELECT EXISTS(SELECT 1 FROM library WHERE id=?)`, request.LibraryID).Scan(&exists); err != nil || !exists {
		errorResponse(w, 400, "Choose a valid destination library")
		return
	}
	jobID, err := queueFileImport(request.LibraryID, filePath, bookdropID)
	if err != nil {
		errorResponse(w, 500, "Unable to queue import")
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"status": "queued", "job_id": jobID})
}

func deleteBookdropFileHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	fileID := chi.URLParam(r, "id")
	appDB.Exec("UPDATE bookdrop_file SET status = 'rejected' WHERE id = ?", fileID)
	w.WriteHeader(http.StatusNoContent)
}

// SSE handler
func handleSSEHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		errorResponse(w, http.StatusInternalServerError, "Streaming not supported")
		return
	}

	fmt.Fprintf(w, "data: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	<-r.Context().Done()
}

// Kobo handlers
func handleKoboAuthHandler(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"authenticated": true,
		"user": map[string]interface{}{
			"userId": "cryptorum-user",
		},
	})
}

func handleKoboSyncHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	// Return books formatted for Kobo consumption
	rows, err := appDB.Query(`
		SELECT b.id, COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       bf.format, bf.path
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		LEFT JOIN book_file bf ON b.id = bf.book_id
		WHERE bf.format IN ('epub', 'pdf')
		  AND `+ownerClause+`
		ORDER BY b.added_at DESC
		LIMIT 100
	`, ownerArgs...)
	if err != nil {
		jsonResponse(w, http.StatusOK, map[string]interface{}{
			"added": []interface{}{}, "changed": []interface{}{},
			"removed": []interface{}{}, "entitlements": []interface{}{},
		})
		return
	}
	defer rows.Close()

	type KoboBook struct {
		BookID       string `json:"BookID"`
		Title        string `json:"Title"`
		Author       string `json:"Author"`
		DownloadURL  string `json:"DownloadUrl"`
		CoverImageID string `json:"CoverImageId"`
	}

	var added []KoboBook
	for rows.Next() {
		var id int64
		var title, authors, format, path string
		if err := rows.Scan(&id, &title, &authors, &format, &path); err != nil {
			continue
		}
		_ = path
		added = append(added, KoboBook{
			BookID:       fmt.Sprintf("cryptorum-%d", id),
			Title:        title,
			Author:       authors,
			DownloadURL:  fmt.Sprintf("/opds/%d/download", id),
			CoverImageID: fmt.Sprintf("cryptorum-cover-%d", id),
		})
	}

	if added == nil {
		added = []KoboBook{}
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"added":        added,
		"changed":      []interface{}{},
		"removed":      []interface{}{},
		"entitlements": added,
	})
}

// Global session store
var sessionStore *auth.Store

const sessionCookieName = "cryptorum_session"
const sessionSignatureCookieName = "cryptorum_sig"

func authFailure(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		errorResponse(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	http.Redirect(w, r, "/login", http.StatusFound)
}

func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if maintenanceMode.Load() {
			errorResponse(w, http.StatusServiceUnavailable, "Maintenance in progress")
			return
		}

		if appConfig.Auth.Mode == "none" {
			if user, err := loadUserByID(1); err == nil {
				ctx := authContextWithUser(r.Context(), user)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		sessionID, _ := r.Cookie(sessionCookieName)

		if sessionStore == nil || sessionID == nil {
			authFailure(w, r)
			return
		}

		session, err := sessionStore.ValidateSession(sessionID.Value)
		if err != nil || session == nil || session.UserID != 1 {
			authFailure(w, r)
			return
		}

		user, err := loadUserByID(session.UserID)
		if err != nil {
			authFailure(w, r)
			return
		}

		ctx := r.Context()
		ctx = authContextWithSession(ctx, session)
		ctx = authContextWithUser(ctx, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type contextKey string

const sessionContextKey contextKey = "session"
const userContextKey contextKey = "user"

func authContextWithSession(ctx context.Context, session *auth.Session) context.Context {
	return context.WithValue(ctx, sessionContextKey, session)
}

func getSessionFromContext(ctx context.Context) *auth.Session {
	session, _ := ctx.Value(sessionContextKey).(*auth.Session)
	return session
}

func authContextWithUser(ctx context.Context, user *AppUser) context.Context {
	return context.WithValue(ctx, userContextKey, user)
}

func getUserFromContext(ctx context.Context) *AppUser {
	user, _ := ctx.Value(userContextKey).(*AppUser)
	return user
}

func loginThrottleKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func loginRetryAfter(key string) (time.Duration, bool) {
	now := time.Now()
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	for entryKey, entry := range loginThrottle.entries {
		if !entry.blockedUntil.IsZero() && now.Before(entry.blockedUntil) {
			continue
		}
		if entry.blockedUntil.IsZero() && now.Sub(entry.firstFailure) < loginAttemptWindow {
			continue
		}
		delete(loginThrottle.entries, entryKey)
	}

	entry, ok := loginThrottle.entries[key]
	if !ok || entry.blockedUntil.IsZero() || now.After(entry.blockedUntil) {
		return 0, false
	}
	return time.Until(entry.blockedUntil), true
}

const maxLoginThrottleEntries = 10_000

func recordLoginFailure(key string) {
	now := time.Now()
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	if len(loginThrottle.entries) >= maxLoginThrottleEntries {
		for entryKey, e := range loginThrottle.entries {
			if (!e.blockedUntil.IsZero() && now.After(e.blockedUntil)) ||
				(e.blockedUntil.IsZero() && now.Sub(e.firstFailure) >= loginAttemptWindow) {
				delete(loginThrottle.entries, entryKey)
			}
		}
		if len(loginThrottle.entries) >= maxLoginThrottleEntries {
			for entryKey := range loginThrottle.entries {
				delete(loginThrottle.entries, entryKey)
				if len(loginThrottle.entries) < maxLoginThrottleEntries {
					break
				}
			}
		}
	}

	entry := loginThrottle.entries[key]
	if entry.firstFailure.IsZero() || now.Sub(entry.firstFailure) > loginAttemptWindow {
		entry = loginThrottleEntry{firstFailure: now}
	}
	entry.failures++
	if entry.failures >= loginMaxFailures {
		entry.blockedUntil = now.Add(loginBlockDuration)
	}
	loginThrottle.entries[key] = entry
}

func clearLoginFailures(key string) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()
	delete(loginThrottle.entries, key)
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if appConfig.Auth.Mode != "password" {
		jsonResponse(w, http.StatusOK, map[string]string{"status": "auth_disabled"})
		return
	}
	throttleKey := loginThrottleKey(r)
	if retryAfter, blocked := loginRetryAfter(throttleKey); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retryAfter.Seconds()))))
		errorResponse(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, loginRequestBodyLimit)

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request")
		return
	}

	if subtle.ConstantTimeCompare([]byte(req.Username), []byte(appConfig.Auth.Username)) != 1 ||
		!auth.VerifyPasswordHash(req.Password, appConfig.Auth.PasswordHash) {
		recordLoginFailure(throttleKey)
		errorResponse(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	clearLoginFailures(throttleKey)

	user, err := loadUserByID(1)
	if err != nil {
		slog.Error("Login matched configured credentials but failed to load the single user", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Authentication store unavailable")
		return
	}

	if sessionStore == nil {
		errorResponse(w, http.StatusInternalServerError, "Session store unavailable")
		return
	}

	session, err := sessionStore.CreateSession(user.ID, user.Username)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to create session")
		return
	}

	recordAppLog("info", "auth", "User signed in", map[string]any{
		"username": user.Username,
		"user_id":  user.ID,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    session.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   shouldUseSecureCookies(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  session.ExpiresAt,
		MaxAge:   int(time.Until(session.ExpiresAt).Seconds()),
	})

	http.SetCookie(w, &http.Cookie{
		Name:     sessionSignatureCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   shouldUseSecureCookies(r),
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
	})

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	sessionID, _ := r.Cookie(sessionCookieName)

	if sessionStore != nil && sessionID != nil {
		sessionStore.DeleteSession(sessionID.Value)
	}

	recordAppLog("info", "auth", "User signed out", nil)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   shouldUseSecureCookies(r),
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     sessionSignatureCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   shouldUseSecureCookies(r),
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
	})

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func authCheckHandler(w http.ResponseWriter, r *http.Request) {
	if appConfig.Auth.Mode == "none" {
		user, err := loadUserByID(1)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Authentication store unavailable")
			return
		}
		jsonResponse(w, http.StatusOK, map[string]interface{}{
			"authenticated": true,
			"auth_disabled": true,
			"auth_mode":     "none",
			"username":      user.Username,
			"user_id":       user.ID,
		})
		return
	}

	sessionID, _ := r.Cookie(sessionCookieName)

	if sessionStore == nil || sessionID == nil {
		jsonResponse(w, http.StatusOK, map[string]bool{"authenticated": false})
		return
	}

	session, err := sessionStore.ValidateSession(sessionID.Value)
	if err != nil || session == nil || session.UserID != 1 {
		jsonResponse(w, http.StatusOK, map[string]bool{"authenticated": false})
		return
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"authenticated": true,
		"auth_disabled": false,
		"auth_mode":     "password",
		"username":      session.Username,
		"user_id":       session.UserID,
	})
}

func shouldUseSecureCookies(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
	return proto == "https" || strings.HasPrefix(proto, "https,")
}
