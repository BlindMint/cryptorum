package main

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ledongthuc/pdf"
)

const statsResponseCacheTTL = 30 * time.Second

type cachedStatsResponse struct {
	payload   []byte
	expiresAt time.Time
}

var statsResponseCache = struct {
	sync.Mutex
	entries map[string]cachedStatsResponse
}{
	entries: make(map[string]cachedStatsResponse),
}

func statsResponseCacheKey(user *AppUser) string {
	if user == nil {
		return fmt.Sprintf("%p:anonymous", appDB)
	}
	if userCanAccessAllData(user) {
		return fmt.Sprintf("%p:admin:%d", appDB, user.ID)
	}
	return fmt.Sprintf("%p:user:%d", appDB, user.ID)
}

func getCachedStatsResponse(key string) ([]byte, bool) {
	now := time.Now()
	statsResponseCache.Lock()
	defer statsResponseCache.Unlock()

	entry, ok := statsResponseCache.entries[key]
	if !ok {
		return nil, false
	}
	if now.After(entry.expiresAt) {
		delete(statsResponseCache.entries, key)
		return nil, false
	}
	return append([]byte(nil), entry.payload...), true
}

func setCachedStatsResponse(key string, payload []byte) {
	statsResponseCache.Lock()
	defer statsResponseCache.Unlock()

	statsResponseCache.entries[key] = cachedStatsResponse{
		payload:   append([]byte(nil), payload...),
		expiresAt: time.Now().Add(statsResponseCacheTTL),
	}
}

func writeJSONBytes(w http.ResponseWriter, status int, payload []byte) {
	w.Header().Set("Content-Type", "application/json")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	}
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// GetStatsHandler returns library and reading statistics
func GetStatsHandler(w http.ResponseWriter, r *http.Request) {
	type FormatCounts struct {
		EPUB  int64 `json:"epub"`
		PDF   int64 `json:"pdf"`
		CBX   int64 `json:"cbx"`
		Audio int64 `json:"audio"`
		Other int64 `json:"other"`
	}

	type ActivityDay struct {
		Date     string `json:"date"`
		Sessions int    `json:"sessions"`
		Minutes  int    `json:"minutes"`
	}

	type GenreCount struct {
		Name  string `json:"name"`
		Count int64  `json:"count"`
	}

	type AuthorCount struct {
		Name  string `json:"name"`
		Count int64  `json:"count"`
	}

	type RatingCount struct {
		Rating float64 `json:"rating"`
		Count  int64   `json:"count"`
	}

	type YearCount struct {
		Year  int   `json:"year"`
		Count int64 `json:"count"`
	}

	type ReadingProgress struct {
		Date  string `json:"date"`
		Pages int64  `json:"pages"`
		Books int64  `json:"books"`
	}

	type CountItem struct {
		Label string `json:"label"`
		Count int64  `json:"count"`
	}

	type StatsResponse struct {
		TotalBooks            int64             `json:"total_books"`
		TotalPages            int64             `json:"total_pages"`
		TotalSeries           int64             `json:"total_series"`
		TotalAuthors          int64             `json:"total_authors"`
		TotalTags             int64             `json:"total_tags"`
		TotalGenres           int64             `json:"total_genres"`
		TotalLanguages        int64             `json:"total_languages"`
		LibraryFirstAddedAt   int64             `json:"library_first_added_at"`
		LibraryLatestAddedAt  int64             `json:"library_latest_added_at"`
		Reading               int64             `json:"reading"`
		Finished              int64             `json:"finished"`
		Unread                int64             `json:"unread"`
		SessionsThisWeek      int64             `json:"sessions_this_week"`
		TotalSessionMinutes   int64             `json:"total_session_minutes"`
		AverageSessionMinutes float64           `json:"average_session_minutes"`
		UntrackedSessions     int64             `json:"untracked_sessions"`
		CurrentReadingStreak  int64             `json:"current_reading_streak"`
		BooksByFormat         FormatCounts      `json:"books_by_format"`
		ReadingActivity       []ActivityDay     `json:"reading_activity"`
		TagDistribution       []GenreCount      `json:"tag_distribution"`
		GenreDistribution     []GenreCount      `json:"genre_distribution"`
		AuthorDistribution    []AuthorCount     `json:"author_distribution"`
		LanguageDistribution  []CountItem       `json:"language_distribution"`
		RatingDistribution    []RatingCount     `json:"rating_distribution"`
		PubYearTimeline       []YearCount       `json:"pub_year_timeline"`
		ReadingProgress       []ReadingProgress `json:"reading_progress"`
		PageCountBuckets      []CountItem       `json:"page_count_buckets"`
		PageCountMissing      int64             `json:"page_count_missing"`
		SessionBuckets        []CountItem       `json:"session_buckets"`
	}

	var stats StatsResponse
	current := getUserFromContext(r.Context())
	cacheKey := statsResponseCacheKey(current)
	if payload, ok := getCachedStatsResponse(cacheKey); ok {
		writeJSONBytes(w, http.StatusOK, payload)
		return
	}

	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	withOwnerArgs := func(extra ...interface{}) []interface{} {
		args := append([]interface{}{}, ownerArgs...)
		return append(args, extra...)
	}
	activeBookExists := `
		AND EXISTS (
			SELECT 1 FROM book_file active_bf
			WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL
		)
		AND ` + bookCatalogAudioVisibilitySQL

	appDB.QueryRow(`
		SELECT COUNT(DISTINCT b.id)
		FROM book b
		JOIN book_file bf ON bf.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND bf.missing_at IS NULL AND `+bookCatalogAudioVisibilitySQL+`
	`, ownerArgs...).Scan(&stats.TotalBooks)
	appDB.QueryRow(`
		SELECT COALESCE(SUM(COALESCE(bm.page_count, 0)), 0)
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists, ownerArgs...).Scan(&stats.TotalPages)
	appDB.QueryRow(`
		SELECT COUNT(DISTINCT bm.series)
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.series IS NOT NULL AND bm.series != ''
	`, ownerArgs...).Scan(&stats.TotalSeries)
	appDB.QueryRow(`
		SELECT COUNT(DISTINCT bm.language)
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.language IS NOT NULL AND bm.language != ''
	`, ownerArgs...).Scan(&stats.TotalLanguages)
	stats.TotalAuthors = countDistinctStatsJSONValues("authors", ownerClause, ownerArgs, activeBookExists)
	stats.TotalTags = countDistinctStatsCombinedTagValues(ownerClause, ownerArgs, activeBookExists)
	stats.TotalGenres = stats.TotalTags
	appDB.QueryRow(`
		SELECT COALESCE(MIN(b.added_at), 0), COALESCE(MAX(b.added_at), 0)
		FROM book b
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists, ownerArgs...).Scan(&stats.LibraryFirstAddedAt, &stats.LibraryLatestAddedAt)
	appDB.QueryRow(`
		SELECT COUNT(DISTINCT rp.book_id)
		FROM reading_progress rp
		JOIN book b ON rp.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE rp.owner_user_id = ? AND `+ownerClause+activeBookExists+` AND rp.status = 'reading'
	`, append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)...).Scan(&stats.Reading)
	appDB.QueryRow(`
		SELECT COUNT(DISTINCT rp.book_id)
		FROM reading_progress rp
		JOIN book b ON rp.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE rp.owner_user_id = ? AND `+ownerClause+activeBookExists+` AND rp.status = 'finished'
	`, append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)...).Scan(&stats.Finished)
	stats.Unread = stats.TotalBooks - stats.Reading - stats.Finished
	if stats.Unread < 0 {
		stats.Unread = 0
	}

	weekAgo := time.Now().AddDate(0, 0, -7).Unix()
	appDB.QueryRow(`
		SELECT COUNT(*)
		FROM reading_session rs
		JOIN book b ON rs.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL+` AND rs.started_at > ?
	`, withOwnerArgs(weekAgo)...).Scan(&stats.SessionsThisWeek)
	appDB.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN activity_tracked = 1 THEN active_seconds ELSE 0 END), 0),
		       COALESCE(AVG(CASE WHEN activity_tracked = 1 THEN active_seconds END), 0),
		       COALESCE(SUM(CASE WHEN activity_tracked = 0 THEN 1 ELSE 0 END), 0)
		FROM reading_session rs
		JOIN book b ON rs.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL, ownerArgs...).Scan(
		&stats.TotalSessionMinutes,
		&stats.AverageSessionMinutes,
		&stats.UntrackedSessions,
	)
	stats.TotalSessionMinutes /= 60
	stats.AverageSessionMinutes /= 60

	// Books by format (count distinct books once per primary format category)
	rows, err := appDB.Query(`
		SELECT
			CASE
				WHEN LOWER(bf.format) = 'epub' THEN 'epub'
				WHEN LOWER(bf.format) = 'pdf' THEN 'pdf'
				WHEN LOWER(bf.format) IN ('cbz', 'cbr', 'cb7', 'cbt') THEN 'cbx'
				WHEN LOWER(bf.format) IN ('mp3', 'm4a', 'm4b', 'flac', 'ogg', 'wav', 'opus', 'aac') THEN 'audio'
				ELSE 'other'
			END AS format_group,
			COUNT(DISTINCT bf.book_id) AS cnt
		FROM book_file bf
		JOIN book b ON bf.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND bf.missing_at IS NULL AND `+bookCatalogAudioVisibilitySQL+`
		GROUP BY format_group
	`, ownerArgs...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var formatGroup string
			var cnt int64
			rows.Scan(&formatGroup, &cnt)
			switch formatGroup {
			case "epub":
				stats.BooksByFormat.EPUB = cnt
			case "pdf":
				stats.BooksByFormat.PDF = cnt
			case "cbx":
				stats.BooksByFormat.CBX = cnt
			case "audio":
				stats.BooksByFormat.Audio = cnt
			default:
				stats.BooksByFormat.Other = cnt
			}
		}
	}

	// Reading activity for last 7 days (DST-safe calendar boundaries)
	stats.ReadingActivity = make([]ActivityDay, 0, 7)
	now := time.Now()
	for i := 6; i >= 0; i-- {
		day := now.AddDate(0, 0, -i)
		dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location()).Unix()
		dayEnd := time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, day.Location()).Unix()

		var sessionCount int
		var totalSeconds int64
		appDB.QueryRow(`
			SELECT COALESCE(SUM(CASE WHEN activity_tracked = 1 THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN activity_tracked = 1 THEN active_seconds ELSE 0 END), 0)
			FROM reading_session rs
			JOIN book b ON rs.book_id = b.id
			JOIN library l ON b.library_id = l.id
			WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL+` AND rs.started_at >= ? AND rs.started_at < ?
		`, withOwnerArgs(dayStart, dayEnd)...).Scan(&sessionCount, &totalSeconds)

		stats.ReadingActivity = append(stats.ReadingActivity, ActivityDay{
			Date:     day.Format("Mon"),
			Sessions: sessionCount,
			Minutes:  int(totalSeconds / 60),
		})
	}

	// Tag distribution. GenreDistribution is kept as a legacy alias.
	genreRows, err := appDB.Query(`
		SELECT COALESCE(bm.tags, '[]'), COALESCE(bm.genres, '[]')
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+`
		  AND ((bm.tags IS NOT NULL AND bm.tags != '[]') OR (bm.genres IS NOT NULL AND bm.genres != '[]'))
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats tag distribution query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	tagCounts := make(map[string]int64)
	for genreRows.Next() {
		var tagsJSON string
		var genresJSON string
		genreRows.Scan(&tagsJSON, &genresJSON)

		for _, genre := range mergeMetadataTagLists(parseMetadataJSONList(tagsJSON), parseMetadataJSONList(genresJSON)) {
			tagCounts[genre]++
		}
	}
	genreRows.Close()

	genreSlice := make([]GenreCount, 0, len(tagCounts))
	for name, cnt := range tagCounts {
		genreSlice = append(genreSlice, GenreCount{Name: name, Count: cnt})
	}
	sort.Slice(genreSlice, func(i, j int) bool {
		if genreSlice[i].Count == genreSlice[j].Count {
			return genreSlice[i].Name < genreSlice[j].Name
		}
		return genreSlice[i].Count > genreSlice[j].Count
	})
	if len(genreSlice) > 10 {
		genreSlice = genreSlice[:10]
	}
	stats.TagDistribution = genreSlice
	stats.GenreDistribution = stats.TagDistribution

	// Author distribution (aggregate all authors after unpacking/normalizing before limiting)
	authorRows, err := appDB.Query(`
		SELECT bm.authors, COUNT(*) as cnt
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.authors IS NOT NULL AND bm.authors != '[]'
		GROUP BY bm.authors
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats author distribution query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	authorByKey := make(map[string]*AuthorCount)
	for authorRows.Next() {
		var authorsJson string
		var cnt int64
		authorRows.Scan(&authorsJson, &cnt)

		var authors []string
		json.Unmarshal([]byte(authorsJson), &authors)
		seenInRow := make(map[string]bool)
		for _, author := range authors {
			key := normalizedAuthorMatchKey(author)
			if key == "" || seenInRow[key] {
				continue
			}
			seenInRow[key] = true
			if existing, ok := authorByKey[key]; ok {
				existing.Count += cnt
			} else {
				authorByKey[key] = &AuthorCount{Name: canonicalAuthorOptionName(author), Count: cnt}
			}
		}
	}
	authorRows.Close()

	authorSlice := make([]AuthorCount, 0, len(authorByKey))
	for _, entry := range authorByKey {
		authorSlice = append(authorSlice, *entry)
	}
	sort.Slice(authorSlice, func(i, j int) bool {
		if authorSlice[i].Count == authorSlice[j].Count {
			return authorSlice[i].Name < authorSlice[j].Name
		}
		return authorSlice[i].Count > authorSlice[j].Count
	})
	if len(authorSlice) > 10 {
		authorSlice = authorSlice[:10]
	}
	stats.AuthorDistribution = authorSlice

	// Language distribution
	languageRows, err := appDB.Query(`
		SELECT COALESCE(bm.language, '') as language, COUNT(*) as cnt
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.language IS NOT NULL AND bm.language != ''
		GROUP BY bm.language
		ORDER BY cnt DESC, bm.language ASC
		LIMIT 10
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats language distribution query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	stats.LanguageDistribution = []CountItem{}
	for languageRows.Next() {
		var language string
		var cnt int64
		languageRows.Scan(&language, &cnt)
		stats.LanguageDistribution = append(stats.LanguageDistribution, CountItem{Label: language, Count: cnt})
	}
	languageRows.Close()

	// Page count histogram using dynamic buckets and a separate missing-page-count total.
	pageRows, err := appDB.Query(`
		SELECT COALESCE(bm.page_count, 0)
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists, ownerArgs...)
	if err != nil {
		slog.Warn("Stats page count query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	var pageCounts []int64
	var maxPageCount int64
	for pageRows.Next() {
		var pageCount int64
		if err := pageRows.Scan(&pageCount); err != nil {
			continue
		}
		if pageCount <= 0 {
			stats.PageCountMissing++
			continue
		}
		pageCounts = append(pageCounts, pageCount)
		if pageCount > maxPageCount {
			maxPageCount = pageCount
		}
	}
	pageRows.Close()

	if len(pageCounts) > 0 {
		bucketSize := maxPageCount / 6
		if bucketSize < 50 {
			bucketSize = 50
		}
		bucketCount := int((maxPageCount + bucketSize - 1) / bucketSize)
		if bucketCount < 4 {
			bucketCount = 4
		}

		stats.PageCountBuckets = make([]CountItem, 0, bucketCount)
		for start := int64(1); start <= maxPageCount; start += bucketSize {
			end := start + bucketSize - 1
			if end > maxPageCount {
				end = maxPageCount
			}
			var cnt int64
			for _, pageCount := range pageCounts {
				if pageCount >= start && pageCount <= end {
					cnt++
				}
			}
			label := fmt.Sprintf("%d-%d", start, end)
			if start == end {
				label = fmt.Sprintf("%d", start)
			}
			stats.PageCountBuckets = append(stats.PageCountBuckets, CountItem{Label: label, Count: cnt})
		}
	}

	// Session duration buckets
	sessionRows, err := appDB.Query(`
		SELECT
			CASE
				WHEN rs.active_seconds < 600 THEN '<10m'
				WHEN rs.active_seconds < 1800 THEN '10-30m'
				WHEN rs.active_seconds < 3600 THEN '30-60m'
				WHEN rs.active_seconds < 7200 THEN '1-2h'
				ELSE '2h+'
			END as bucket,
			COUNT(*) as cnt
		FROM reading_session rs
		JOIN book b ON rs.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL+` AND rs.activity_tracked = 1
		GROUP BY bucket
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats session buckets query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	stats.SessionBuckets = []CountItem{}
	for sessionRows.Next() {
		var bucket string
		var cnt int64
		sessionRows.Scan(&bucket, &cnt)
		stats.SessionBuckets = append(stats.SessionBuckets, CountItem{Label: bucket, Count: cnt})
	}
	sessionRows.Close()
	sort.Slice(stats.SessionBuckets, func(i, j int) bool {
		order := map[string]int{"<10m": 0, "10-30m": 1, "30-60m": 2, "1-2h": 3, "2h+": 4}
		return order[stats.SessionBuckets[i].Label] < order[stats.SessionBuckets[j].Label]
	})

	// Current reading streak from most recent session days (resets if latest day is before yesterday)
	streakRows, err := appDB.Query(`
		SELECT DISTINCT date(rs.started_at, 'unixepoch', 'localtime') as day
		FROM reading_session rs
		JOIN book b ON rs.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL+`
		ORDER BY day DESC
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats reading streak query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	var streakDays []string
	for streakRows.Next() {
		var day string
		streakRows.Scan(&day)
		streakDays = append(streakDays, day)
	}
	streakRows.Close()
	if len(streakDays) > 0 {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		yesterday := today.AddDate(0, 0, -1)
		current, err := time.Parse("2006-01-02", streakDays[0])
		if err == nil && (current.Equal(today) || current.Equal(yesterday)) {
			streak := int64(1)
			for i := 1; i < len(streakDays); i++ {
				day, err := time.Parse("2006-01-02", streakDays[i])
				if err != nil {
					break
				}
				if current.AddDate(0, 0, -1).Equal(day) {
					streak++
					current = day
					continue
				}
				break
			}
			stats.CurrentReadingStreak = streak
		}
	}

	// Rating distribution
	ratingRows, err := appDB.Query(`
		SELECT ROUND(bm.rating, 0) as rating, COUNT(*) as cnt
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.rating > 0
		GROUP BY ROUND(bm.rating, 0)
		ORDER BY rating
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats rating distribution query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	stats.RatingDistribution = []RatingCount{}
	for ratingRows.Next() {
		var rating float64
		var cnt int64
		ratingRows.Scan(&rating, &cnt)
		stats.RatingDistribution = append(stats.RatingDistribution, RatingCount{Rating: rating, Count: cnt})
	}
	ratingRows.Close()

	// Publication year timeline
	yearRows, err := appDB.Query(`
		SELECT bm.pub_date, COUNT(*) as cnt
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.pub_date IS NOT NULL AND bm.pub_date != '' AND LENGTH(bm.pub_date) >= 4
		GROUP BY bm.pub_date
		ORDER BY bm.pub_date
	`, ownerArgs...)
	if err != nil {
		slog.Warn("Stats publication year query failed", "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to load statistics")
		return
	}
	stats.PubYearTimeline = []YearCount{}
	for yearRows.Next() {
		var pubDate string
		var cnt int64
		yearRows.Scan(&pubDate, &cnt)

		// Extract year from date string (assuming YYYY or YYYY-MM-DD format)
		if len(pubDate) >= 4 {
			year, err := strconv.Atoi(pubDate[:4])
			if err == nil && year > 0 {
				found := false
				for i, existing := range stats.PubYearTimeline {
					if existing.Year == year {
						stats.PubYearTimeline[i].Count += cnt
						found = true
						break
					}
				}
				if !found {
					stats.PubYearTimeline = append(stats.PubYearTimeline, YearCount{Year: year, Count: cnt})
				}
			}
		}
	}
	yearRows.Close()

	// Reading progress over time (books finished per day for last 30 days)
	stats.ReadingProgress = []ReadingProgress{}
	now2 := time.Now()
	for i := 29; i >= 0; i-- {
		day := now2.AddDate(0, 0, -i)
		dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location()).Unix()
		dayEnd := dayStart + 86400

		var booksRead int64
		appDB.QueryRow(`
			SELECT COUNT(DISTINCT rs.book_id)
			FROM reading_session rs
			JOIN book b ON rs.book_id = b.id
			JOIN library l ON b.library_id = l.id
			WHERE `+ownerClause+` AND `+bookCatalogAudioVisibilitySQL+` AND rs.started_at >= ? AND rs.started_at < ?
		`, withOwnerArgs(dayStart, dayEnd)...).Scan(&booksRead)

		stats.ReadingProgress = append(stats.ReadingProgress, ReadingProgress{
			Date:  day.Format("2006-01-02"),
			Pages: 0,
			Books: booksRead,
		})
	}

	payload, err := json.Marshal(stats)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to encode stats")
		return
	}
	setCachedStatsResponse(cacheKey, payload)
	writeJSONBytes(w, http.StatusOK, payload)
}

func countDistinctStatsJSONValues(column, ownerClause string, ownerArgs []interface{}, activeBookExists string) int64 {
	rows, err := appDB.Query(`
		SELECT bm.`+column+`
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+` AND bm.`+column+` IS NOT NULL AND bm.`+column+` != '[]' AND bm.`+column+` != ''
	`, ownerArgs...)
	if err != nil {
		return 0
	}
	defer rows.Close()

	values := make(map[string]bool)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var items []string
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			continue
		}
		for _, item := range items {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if column == "authors" {
				item = normalizedAuthorMatchKey(item)
			}
			if item != "" {
				values[item] = true
			}
		}
	}
	return int64(len(values))
}

func countDistinctStatsCombinedTagValues(ownerClause string, ownerArgs []interface{}, activeBookExists string) int64 {
	rows, err := appDB.Query(`
		SELECT COALESCE(bm.tags, '[]'), COALESCE(bm.genres, '[]')
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
		WHERE `+ownerClause+activeBookExists+`
		  AND ((bm.tags IS NOT NULL AND bm.tags != '[]') OR (bm.genres IS NOT NULL AND bm.genres != '[]'))
	`, ownerArgs...)
	if err != nil {
		return 0
	}
	defer rows.Close()

	values := make(map[string]bool)
	for rows.Next() {
		var tagsJSON string
		var genresJSON string
		if err := rows.Scan(&tagsJSON, &genresJSON); err != nil {
			continue
		}
		for _, value := range mergeMetadataTagLists(parseMetadataJSONList(tagsJSON), parseMetadataJSONList(genresJSON)) {
			if value != "" {
				values[value] = true
			}
		}
	}
	return int64(len(values))
}

// GetBookTextHandler extracts plain text from any supported book format for the speed reader
func GetBookTextHandler(w http.ResponseWriter, r *http.Request) {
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

	type fileResult struct {
		Path   string
		Format string
	}

	var files []fileResult
	if strings.TrimSpace(r.URL.Query().Get("file_id")) != "" {
		filePath, format, selectErr := selectBookFileForRequest(r, bookIDInt, requestedFormat)
		if selectErr != nil {
			errorResponse(w, http.StatusNotFound, "Book file not found")
			return
		}
		files = append(files, fileResult{Path: filePath, Format: format})
	}

	if len(files) == 0 {
		rows, err := appDB.Query(`
		SELECT path, format FROM book_file WHERE book_id = ? AND missing_at IS NULL
		ORDER BY id
	`, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to query book files")
			return
		}
		defer rows.Close()

		for rows.Next() {
			var fr fileResult
			if err := rows.Scan(&fr.Path, &fr.Format); err != nil {
				continue
			}
			files = append(files, fr)
		}
	}

	if len(files) == 0 {
		errorResponse(w, http.StatusNotFound, "No files found for book")
		return
	}

	var text string
	var lastErr error
	matchedRequested := false
	attemptedSupported := false

	for _, file := range files {
		format := strings.ToLower(file.Format)
		if requestedFormat != "" && !strings.EqualFold(format, requestedFormat) {
			continue
		}
		matchedRequested = true
		filePath := translateHostPathToContainerPath(file.Path)
		switch format {
		case "pdf":
			attemptedSupported = true
			text, lastErr = extractPdfText(bookID, filePath)
			if lastErr == nil {
				goto success
			}
		case "txt", "text":
			attemptedSupported = true
			f, err := os.Open(filePath)
			if err != nil {
				lastErr = err
				continue
			}
			const maxPlainTextBytes = 64 << 20
			data, err := io.ReadAll(io.LimitReader(f, maxPlainTextBytes+1))
			f.Close()
			if err != nil {
				lastErr = err
				continue
			}
			if len(data) > maxPlainTextBytes {
				lastErr = fmt.Errorf("text file exceeds 64 MB limit")
				continue
			}
			text = string(data)
			goto success
		default:
			if isSupportedTextBookFormat(format) {
				attemptedSupported = true
				result, err := ensureProcessedTextBook(bookID, filePath, format)
				if err == nil {
					text = result.PlainText
					goto success
				}
				lastErr = err
				continue
			}
		}
	}

	if requestedFormat != "" && !matchedRequested {
		errorResponse(w, http.StatusNotFound, "Requested format not found for book")
		return
	}
	if !attemptedSupported {
		errorResponse(w, http.StatusUnsupportedMediaType, "Book does not have a text-extractable file format")
		return
	}
	if lastErr != nil {
		errorResponse(w, http.StatusInternalServerError, fmt.Sprintf("Failed to extract text: %v", lastErr))
		return
	}

success:
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(text))
}

// GetEpubTextHandler extracts plain text from an EPUB for the speed reader
func GetEpubTextHandler(w http.ResponseWriter, r *http.Request) {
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
		errorResponse(w, http.StatusNotFound, "EPUB file not found")
		return
	}
	if !isSupportedTextBookFormat(format) {
		errorResponse(w, http.StatusBadRequest, fmt.Sprintf(
			"Format '%s' is not supported for speed reading.", format,
		))
		return
	}

	filePath = translateHostPathToContainerPath(filePath)
	result, err := ensureProcessedTextBook(bookID, filePath, format)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, fmt.Sprintf("Failed to extract text: %v", err))
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(result.PlainText))
}

type epubContainer struct {
	Rootfiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

type epubPackage struct {
	Manifest []struct {
		ID        string `xml:"id,attr"`
		Href      string `xml:"href,attr"`
		MediaType string `xml:"media-type,attr"`
	} `xml:"manifest>item"`
	Spine []struct {
		IDRef string `xml:"idref,attr"`
	} `xml:"spine>itemref"`
}

func extractEpubText(filePath string) (string, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	// Build a lookup map for fast file access
	fileMap := make(map[string]*zip.File)
	for _, f := range zr.File {
		fileMap[f.Name] = f
	}

	// Find OPF path from META-INF/container.xml
	opfPath := ""
	if cf, ok := fileMap["META-INF/container.xml"]; ok {
		rc, err := cf.Open()
		if err == nil {
			var container epubContainer
			xml.NewDecoder(rc).Decode(&container)
			rc.Close()
			if len(container.Rootfiles) > 0 {
				opfPath = container.Rootfiles[0].FullPath
			}
		}
	}

	// Fallback: find any .opf file
	if opfPath == "" {
		for name := range fileMap {
			if strings.HasSuffix(strings.ToLower(name), ".opf") {
				opfPath = name
				break
			}
		}
	}
	if opfPath == "" {
		return "", fmt.Errorf("OPF not found in EPUB")
	}

	// Parse OPF
	opfDir := filepath.Dir(opfPath)
	if opfDir == "." {
		opfDir = ""
	}

	var pkg epubPackage
	if of, ok := fileMap[opfPath]; ok {
		rc, err := of.Open()
		if err == nil {
			xml.NewDecoder(rc).Decode(&pkg)
			rc.Close()
		}
	}

	// Build manifest map: id -> resolved path
	manifestMap := make(map[string]string)
	for _, item := range pkg.Manifest {
		if isHTMLMediaType(item.MediaType) {
			href := item.Href
			if unescaped, err := url.PathUnescape(href); err == nil {
				href = unescaped
			}
			if opfDir != "" {
				href = opfDir + "/" + href
			}
			manifestMap[item.ID] = filepath.ToSlash(filepath.Clean(href))
		}
	}

	// Extract text in spine order
	var sb strings.Builder
	for _, spine := range pkg.Spine {
		href, ok := manifestMap[spine.IDRef]
		if !ok {
			continue
		}
		f, ok := fileMap[href]
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			continue
		}
		sb.WriteString(stripHTMLTags(string(data)))
		sb.WriteString(" ")
	}

	// Collapse whitespace
	return strings.Join(strings.Fields(sb.String()), " "), nil
}

var htmlBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "br": true,
	"caption": true, "dd": true, "div": true, "dl": true, "dt": true,
	"figcaption": true, "figure": true, "footer": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "header": true, "hr": true,
	"li": true, "main": true, "nav": true, "ol": true, "p": true, "pre": true,
	"section": true, "table": true, "td": true, "th": true, "title": true,
	"tr": true, "ul": true,
}

func parseHTMLTagName(raw string) (name string, closing bool) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "/") {
		closing = true
		s = strings.TrimSpace(s[1:])
	}
	end := 0
	for end < len(s) {
		c := s[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == ':' {
			end++
			continue
		}
		break
	}
	return strings.ToLower(s[:end]), closing
}

// stripHTMLTags removes HTML/XML tags, comments, and script/style blocks while
// preserving inline word continuity and decoding all HTML entities.
func stripHTMLTags(s string) string {
	var result strings.Builder
	result.Grow(len(s))
	skipTag := ""

	for i := 0; i < len(s); {
		if s[i] == '<' {
			// HTML comment
			if strings.HasPrefix(s[i:], "<!--") {
				if end := strings.Index(s[i+4:], "-->"); end >= 0 {
					i += 4 + end + 3
					continue
				}
				break
			}
			// Find closing '>' respecting quoted attribute values
			gt := -1
			var quote byte
			for j := i + 1; j < len(s); j++ {
				ch := s[j]
				if quote != 0 {
					if ch == quote {
						quote = 0
					}
				} else if ch == '"' || ch == '\'' {
					quote = ch
				} else if ch == '>' {
					gt = j
					break
				}
			}
			if gt == -1 {
				break
			}

			rawTag := s[i+1 : gt]
			name, closing := parseHTMLTagName(rawTag)
			i = gt + 1

			if skipTag != "" {
				if closing && name == skipTag {
					skipTag = ""
				}
				continue
			}

			if !closing && (name == "script" || name == "style") && !strings.HasSuffix(strings.TrimSpace(rawTag), "/") {
				skipTag = name
				result.WriteByte(' ')
				continue
			}

			if htmlBlockTags[name] {
				result.WriteByte(' ')
			}
			continue
		}

		if skipTag != "" {
			i++
			continue
		}

		nextTag := strings.IndexByte(s[i:], '<')
		if nextTag == -1 {
			result.WriteString(s[i:])
			break
		}
		result.WriteString(s[i : i+nextTag])
		i += nextTag
	}

	decoded := html.UnescapeString(result.String())
	return strings.ReplaceAll(decoded, "\u00a0", " ")
}

// extractPdfText extracts text from a PDF file, using a per-book cache when possible.
func extractPdfText(bookID, filePath string) (string, error) {
	if text, err := loadCachedPdfText(bookID, filePath); err == nil && strings.TrimSpace(text) != "" {
		return text, nil
	}

	if text, err := extractPdfTextWithPdftotext(filePath); err == nil && strings.TrimSpace(text) != "" {
		_ = saveCachedPdfText(bookID, filePath, text)
		return text, nil
	}

	if text, err := extractPdfTextWithCalibre(filePath); err == nil && strings.TrimSpace(text) != "" {
		_ = saveCachedPdfText(bookID, filePath, text)
		return text, nil
	}

	file, r, err := pdf.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to open PDF: %w", err)
	}
	defer file.Close()

	var sb strings.Builder
	totalPages := r.NumPage()

	for pageNum := 1; pageNum <= totalPages; pageNum++ {
		p := r.Page(pageNum)
		if p.V.IsNull() {
			continue
		}

		text, err := p.GetPlainText(nil)
		if err != nil {
			continue
		}

		sb.WriteString(text)
		sb.WriteString(" ")
	}

	text := strings.Join(strings.Fields(sb.String()), " ")
	if strings.TrimSpace(text) != "" {
		_ = saveCachedPdfText(bookID, filePath, text)
	}
	return text, nil
}

func getPdfTextCachePath(bookID, sourcePath string) string {
	sum := sha1.Sum([]byte(sourcePath))
	cacheName := hex.EncodeToString(sum[:]) + ".txt"
	return filepath.Join(appConfig.GetBookCachePath(), bookID, "pdf-text", cacheName)
}

func loadCachedPdfText(bookID, sourcePath string) (string, error) {
	cachePath := getPdfTextCachePath(bookID, sourcePath)
	cacheInfo, err := os.Stat(cachePath)
	if err != nil {
		return "", err
	}

	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return "", err
	}

	if cacheInfo.ModTime().Before(sourceInfo.ModTime()) {
		return "", fmt.Errorf("cached pdf text is stale")
	}

	data, err := os.ReadFile(cachePath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func saveCachedPdfText(bookID, sourcePath, text string) error {
	cachePath := getPdfTextCachePath(bookID, sourcePath)
	if err := os.MkdirAll(filepath.Dir(cachePath), 0755); err != nil {
		return err
	}

	if err := os.WriteFile(cachePath, []byte(text), 0644); err != nil {
		return err
	}

	sourceInfo, err := os.Stat(sourcePath)
	if err == nil {
		_ = os.Chtimes(cachePath, sourceInfo.ModTime(), sourceInfo.ModTime())
	}

	return nil
}

func extractPdfTextWithPdftotext(filePath string) (string, error) {
	pdftotextPath, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Avoid -layout so multi-column PDFs extract in reading order instead of interleaving columns.
	cmd := exec.CommandContext(ctx, pdftotextPath, "-enc", "UTF-8", "-nopgbrk", filePath, "-")
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("pdftotext failed: %s", strings.TrimSpace(stderr.String()))
	}

	return normalizeSpeedReaderText(stdout.String()), nil
}

func extractPdfTextWithCalibre(filePath string) (string, error) {
	calibrePath, err := exec.LookPath("ebook-convert")
	if err != nil {
		return "", err
	}

	tempDir, err := os.MkdirTemp("", "cryptorum-pdf-text-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tempDir)

	outputPath := filepath.Join(tempDir, "book.txt")
	ctx, cancel := context.WithTimeout(context.Background(), calibreConvertTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, calibrePath, filePath, outputPath)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ebook-convert failed: %s", strings.TrimSpace(stderr.String()))
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		return "", err
	}
	return normalizeSpeedReaderText(string(data)), nil
}

func normalizeSpeedReaderText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	var sb strings.Builder
	sb.Grow(len(text))
	inWhitespace := false
	for _, r := range text {
		if r == '\n' || r == '\t' || r == ' ' || r == '\f' {
			if !inWhitespace {
				sb.WriteByte(' ')
				inWhitespace = true
			}
			continue
		}
		sb.WriteRune(r)
		inWhitespace = false
	}

	normalized := strings.TrimSpace(sb.String())
	replacements := []struct {
		old string
		new string
	}{
		{" ,", ","},
		{" .", "."},
		{" ;", ";"},
		{" :", ":"},
		{" !", "!"},
		{" ?", "?"},
		{" )", ")"},
		{" ]", "]"},
		{" }", "}"},
		{"( ", "("},
		{"[ ", "["},
		{"{ ", "{"},
	}
	for _, replacement := range replacements {
		normalized = strings.ReplaceAll(normalized, replacement.old, replacement.new)
	}
	return normalized
}
