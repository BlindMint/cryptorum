package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"cryptorum/internal/coverprefs"
	"cryptorum/internal/covers"
	"cryptorum/internal/metadata"
	"cryptorum/internal/metaprotection"
)

// MetadataProvider represents a metadata provider
type MetadataProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MetadataCandidate represents a metadata candidate from a provider
type MetadataCandidate struct {
	Provider    string   `json:"provider"`
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Series      string   `json:"series,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	PubDate     string   `json:"pub_date,omitempty"`
	Description string   `json:"description,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	ASIN        string   `json:"asin,omitempty"`
	CoverURL    string   `json:"cover_url,omitempty"`
	PageCount   int      `json:"page_count,omitempty"`
	Language    string   `json:"language,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Genres      []string `json:"genres,omitempty"` // Legacy compatibility alias for provider categories.
	MatchScore  float64  `json:"match_score,omitempty"`
}

type MetadataSearchFields struct {
	Query     string
	Title     string
	Author    string
	ISBN      string
	ASIN      string
	Series    string
	Publisher string
	Provider  string
	Strict    bool
}

type MetadataProviderDiagnostic struct {
	Provider string `json:"provider"`
	Query    string `json:"query,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Status   string `json:"status"`
	Count    int    `json:"count"`
	Error    string `json:"error,omitempty"`
}

type MetadataSearchResponse struct {
	Results     []MetadataCandidate          `json:"results"`
	Diagnostics []MetadataProviderDiagnostic `json:"diagnostics,omitempty"`
}

type metadataSearchVariant struct {
	Fields MetadataSearchFields
	Query  string
	Mode   string
	Bonus  float64
}

type metadataSearchCacheEntry struct {
	Candidates []MetadataCandidate
	ExpiresAt  time.Time
}

var metadataSearchCache = struct {
	sync.Mutex
	entries map[string]metadataSearchCacheEntry
}{
	entries: map[string]metadataSearchCacheEntry{},
}

const (
	metadataSearchCacheTTL        = 10 * time.Minute
	maxMetadataSearchCacheEntries = 256
	maxMetadataProviderBodyBytes  = 4 << 20
	metadataProviderUserAgent     = "Cryptorum/1.0 (+https://github.com/BlindMint/cryptorum)"
)

var metadataProviderHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
}

func metadataHTTPGet(ctx context.Context, apiURL string) ([]byte, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", metadataProviderUserAgent)
	resp, err := metadataProviderHTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, resp.StatusCode, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataProviderBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// flexibleString unmarshals a JSON string, first non-empty string in a JSON
// array, or JSON number (e.g. Open Library publish_date / first_publish_year).
type flexibleString string

func (f *flexibleString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*f = flexibleString(strings.TrimSpace(single))
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		for _, item := range list {
			if s := strings.TrimSpace(item); s != "" {
				*f = flexibleString(s)
				return nil
			}
		}
		*f = ""
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		*f = flexibleString(num.String())
		return nil
	}
	*f = ""
	return nil
}

const (
	metadataSearchModeGeneric = "generic"
	metadataSearchModeISBN    = "isbn"
	metadataSearchModeASIN    = "asin"
)

// GoogleBooksResponse represents the Google Books API response
type GoogleBooksResponse struct {
	Items []GoogleBooksItem `json:"items,omitempty"`
}

// GoogleBooksItem represents a Google Books item
type GoogleBooksItem struct {
	VolumeInfo GoogleBooksVolumeInfo `json:"volumeInfo"`
	ID         string                `json:"id"`
}

// GoogleBooksVolumeInfo represents volume info from Google Books
type GoogleBooksVolumeInfo struct {
	Title         string   `json:"title"`
	Authors       []string `json:"authors"`
	Publisher     string   `json:"publisher"`
	PublishedDate string   `json:"publishedDate"`
	Description   string   `json:"description"`
	ISBN          []struct {
		Identifier string `json:"identifier"`
		Type       string `json:"type"`
	} `json:"industryIdentifiers"`
	PageCount     int      `json:"pageCount"`
	Categories    []string `json:"categories"`
	Language      string   `json:"language"`
	AverageRating float64  `json:"averageRating"`
	ImageLinks    struct {
		SmallThumbnail string `json:"smallThumbnail"`
		Thumbnail      string `json:"thumbnail"`
	} `json:"imageLinks"`
}

// OpenLibraryResponse represents the Open Library API response
type OpenLibraryResponse struct {
	Title      string   `json:"title"`
	AuthorName []string `json:"author_name"`
	Publisher  []string `json:"publisher"`
	ISBN       []string `json:"isbn"`
	CoverID    int      `json:"cover_i"`
	Authors    []struct {
		Name string `json:"name"`
	} `json:"authors"`
	Publishers []struct {
		Name string `json:"name"`
	} `json:"publishers"`
	PublishDate         flexibleString `json:"publish_date"`
	FirstPublishYear    int            `json:"first_publish_year"`
	NumberOfPages       int            `json:"number_of_pages"`
	NumberOfPagesMedian int            `json:"number_of_pages_median"`
	ISBN10              []string       `json:"isbn_10"`
	ISBN13              []string       `json:"isbn_13"`
	Amazon              []string       `json:"amazon"`
	Covers              []int          `json:"covers"`
}

// ListProvidersHandler returns available metadata providers
func ListProvidersHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	providers := []MetadataProvider{
		{ID: "google_books", Name: "Google Books"},
		{ID: "open_library", Name: "Open Library"},
		{ID: "bookbrainz", Name: "BookBrainz"},
		{ID: "library_of_congress", Name: "Library of Congress"},
		{ID: "wikidata", Name: "Wikidata"},
		{ID: "internet_archive", Name: "Internet Archive"},
	}

	jsonResponse(w, http.StatusOK, providers)
}

// SearchMetadataHandler searches for metadata from providers
func SearchMetadataHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	values := r.URL.Query()
	includeDiagnostics := parseBoolQuery(values.Get("include_diagnostics")) || parseBoolQuery(values.Get("diagnostics"))
	fields := MetadataSearchFields{
		Query:     strings.TrimSpace(values.Get("q")),
		Title:     strings.TrimSpace(values.Get("title")),
		Author:    strings.TrimSpace(values.Get("author")),
		ISBN:      strings.TrimSpace(values.Get("isbn")),
		ASIN:      strings.TrimSpace(values.Get("asin")),
		Series:    strings.TrimSpace(values.Get("series")),
		Publisher: strings.TrimSpace(values.Get("publisher")),
		Provider:  strings.TrimSpace(values.Get("provider")),
		Strict:    parseBoolQuery(values.Get("strict")),
	}
	query := metadataFieldsQuery(fields)

	if query == "" {
		errorResponse(w, http.StatusBadRequest, "Query parameter 'q' is required")
		return
	}

	candidates, diagnostics := searchMetadataCandidatesWithDiagnostics(fields)
	if candidates == nil {
		candidates = []MetadataCandidate{}
	}
	if len(candidates) == 0 && metadataDiagnosticsAllFailed(diagnostics) {
		message := metadataDiagnosticsSummary(diagnostics)
		recordAppLog("warn", "metadata", "Metadata lookup providers failed", map[string]any{
			"query":       query,
			"provider":    fields.Provider,
			"diagnostics": diagnostics,
		})
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{
			"error":       message,
			"diagnostics": diagnostics,
		})
		return
	}

	if limitValue := strings.TrimSpace(values.Get("limit")); limitValue != "" {
		if limit, err := strconv.Atoi(limitValue); err == nil && limit > 0 && len(candidates) > limit {
			candidates = candidates[:limit]
		}
	}

	writeMetadataSearchResponse(w, candidates, diagnostics, includeDiagnostics)
}

func writeMetadataSearchResponse(
	w http.ResponseWriter,
	candidates []MetadataCandidate,
	diagnostics []MetadataProviderDiagnostic,
	includeDiagnostics bool,
) {
	if includeDiagnostics {
		jsonResponse(w, http.StatusOK, MetadataSearchResponse{
			Results:     candidates,
			Diagnostics: diagnostics,
		})
		return
	}

	jsonResponse(w, http.StatusOK, candidates)
}

func metadataFieldsQuery(fields MetadataSearchFields) string {
	if strings.TrimSpace(fields.Query) != "" {
		return strings.TrimSpace(fields.Query)
	}
	queryParts := []string{
		fields.Title,
		fields.Author,
		fields.ISBN,
		fields.ASIN,
		fields.Series,
		fields.Publisher,
	}
	return strings.TrimSpace(strings.Join(queryParts, " "))
}

func searchMetadataCandidates(fields MetadataSearchFields) []MetadataCandidate {
	candidates, _ := searchMetadataCandidatesWithDiagnostics(fields)
	return candidates
}

func searchMetadataCandidatesWithDiagnostics(fields MetadataSearchFields) ([]MetadataCandidate, []MetadataProviderDiagnostic) {
	variants := metadataSearchVariants(fields)
	if len(variants) == 0 {
		return nil, nil
	}

	bestByKey := map[string]MetadataCandidate{}
	resultsByQuery := map[string][]MetadataCandidate{}
	diagnosticsByQuery := map[string][]MetadataProviderDiagnostic{}
	var diagnostics []MetadataProviderDiagnostic
	for _, variant := range variants {
		resultKey := metadataSearchVariantKey(variant)
		results, ok := resultsByQuery[resultKey]
		if !ok {
			results, diagnosticsByQuery[resultKey] = fetchMetadataCandidatesWithDiagnostics(variant.Query, fields.Provider, variant.Mode)
			resultsByQuery[resultKey] = results
		}
		diagnostics = append(diagnostics, diagnosticsByQuery[resultKey]...)
		for _, candidate := range results {
			candidate.MatchScore = scoreMetadataCandidateForFields(variant.Fields, candidate) + variant.Bonus + providerMatchBonus(candidate.Provider)
			key := metadataCandidateKey(candidate)
			existing, exists := bestByKey[key]
			if !exists || candidate.MatchScore > existing.MatchScore {
				bestByKey[key] = candidate
			}
		}
	}

	var candidates []MetadataCandidate
	for _, candidate := range bestByKey {
		candidates = append(candidates, candidate)
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].MatchScore == candidates[j].MatchScore {
			leftTitle := normalizeMetadataSearchText(candidates[i].Title)
			rightTitle := normalizeMetadataSearchText(candidates[j].Title)
			if leftTitle != rightTitle {
				return leftTitle < rightTitle
			}
			leftAuthors := normalizeMetadataSearchText(strings.Join(candidates[i].Authors, " "))
			rightAuthors := normalizeMetadataSearchText(strings.Join(candidates[j].Authors, " "))
			if leftAuthors != rightAuthors {
				return leftAuthors < rightAuthors
			}
			if candidates[i].Provider != candidates[j].Provider {
				return candidates[i].Provider < candidates[j].Provider
			}
			return normalizeISBN(candidates[i].ISBN) < normalizeISBN(candidates[j].ISBN)
		}
		return candidates[i].MatchScore > candidates[j].MatchScore
	})

	return candidates, diagnostics
}

func metadataSearchVariants(fields MetadataSearchFields) []metadataSearchVariant {
	baseQuery := metadataFieldsQuery(fields)
	if baseQuery == "" {
		return nil
	}

	variants := []metadataSearchVariant{{
		Fields: fields,
		Query:  baseQuery,
		Mode:   metadataSearchModeGeneric,
	}}

	if isbn := normalizeISBN(fields.ISBN); isbn != "" {
		variants = appendMetadataSearchVariant(variants, metadataSearchVariant{
			Fields: MetadataSearchFields{ISBN: fields.ISBN},
			Query:  isbn,
			Mode:   metadataSearchModeISBN,
			Bonus:  18,
		})
	}
	if asin := normalizeASIN(fields.ASIN); asin != "" {
		variants = appendMetadataSearchVariant(variants, metadataSearchVariant{
			Fields: MetadataSearchFields{ASIN: fields.ASIN},
			Query:  asin,
			Mode:   metadataSearchModeASIN,
			Bonus:  12,
		})
	}

	if strings.TrimSpace(fields.Query) != "" {
		return variants
	}
	if fields.Strict {
		return variants
	}

	title := strings.TrimSpace(fields.Title)
	author := strings.TrimSpace(fields.Author)
	if title != "" && author != "" {
		swappedFields := MetadataSearchFields{
			Title:     author,
			Author:    title,
			ISBN:      fields.ISBN,
			ASIN:      fields.ASIN,
			Series:    fields.Series,
			Publisher: fields.Publisher,
		}
		swappedQuery := metadataFieldsQuery(swappedFields)
		if swappedQuery != "" && normalizeMetadataSearchText(swappedQuery) != normalizeMetadataSearchText(baseQuery) {
			variants = append(variants, metadataSearchVariant{
				Fields: swappedFields,
				Query:  swappedQuery,
				Mode:   metadataSearchModeGeneric,
				Bonus:  8,
			})
		}
		return variants
	}

	if title != "" && author == "" {
		authorOnlyFields := MetadataSearchFields{
			Author:    title,
			ISBN:      fields.ISBN,
			ASIN:      fields.ASIN,
			Series:    fields.Series,
			Publisher: fields.Publisher,
		}
		if query := metadataFieldsQuery(authorOnlyFields); query != "" {
			variants = append(variants, metadataSearchVariant{
				Fields: authorOnlyFields,
				Query:  query,
				Mode:   metadataSearchModeGeneric,
				Bonus:  5,
			})
		}
	}

	if author != "" && title == "" {
		titleOnlyFields := MetadataSearchFields{
			Title:     author,
			ISBN:      fields.ISBN,
			ASIN:      fields.ASIN,
			Series:    fields.Series,
			Publisher: fields.Publisher,
		}
		if query := metadataFieldsQuery(titleOnlyFields); query != "" {
			variants = append(variants, metadataSearchVariant{
				Fields: titleOnlyFields,
				Query:  query,
				Mode:   metadataSearchModeGeneric,
				Bonus:  5,
			})
		}
	}

	return variants
}

func appendMetadataSearchVariant(variants []metadataSearchVariant, variant metadataSearchVariant) []metadataSearchVariant {
	key := metadataSearchVariantKey(variant)
	for _, existing := range variants {
		if metadataSearchVariantKey(existing) == key {
			return variants
		}
	}
	return append(variants, variant)
}

func metadataSearchVariantKey(variant metadataSearchVariant) string {
	return normalizedMetadataSearchMode(variant.Mode) + "|" + normalizeMetadataSearchText(variant.Query)
}

func normalizedMetadataSearchMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return metadataSearchModeGeneric
	}
	return mode
}

func parseBoolQuery(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func fetchMetadataCandidates(query, provider, mode string) []MetadataCandidate {
	candidates, _ := fetchMetadataCandidatesWithDiagnostics(query, provider, mode)
	return candidates
}

func fetchMetadataCandidatesWithDiagnostics(query, provider, mode string) ([]MetadataCandidate, []MetadataProviderDiagnostic) {
	cacheKey := metadataSearchCacheKey(query, provider, mode)
	if cached, ok := getCachedMetadataCandidates(cacheKey); ok {
		return cached, []MetadataProviderDiagnostic{{
			Provider: "cache",
			Query:    query,
			Mode:     normalizedMetadataSearchMode(mode),
			Status:   "ok",
			Count:    len(cached),
		}}
	}

	candidates, cacheable, diagnostics := fetchMetadataCandidatesUncached(query, provider, mode)
	if cacheable {
		setCachedMetadataCandidates(cacheKey, candidates)
	}
	return candidates, diagnostics
}

func fetchMetadataCandidatesUncached(query, provider, mode string) ([]MetadataCandidate, bool, []MetadataProviderDiagnostic) {
	var candidates []MetadataCandidate
	successfulRequests := 0
	var diagnostics []MetadataProviderDiagnostic
	mode = normalizedMetadataSearchMode(mode)
	isbnQuery := normalizeISBN(query)
	recordProviderResult := func(providerName string, requestQuery string, results []MetadataCandidate, err error) {
		diagnostic := MetadataProviderDiagnostic{
			Provider: providerName,
			Query:    requestQuery,
			Mode:     mode,
			Count:    len(results),
		}
		if err != nil {
			diagnostic.Status = "failed"
			diagnostic.Error = err.Error()
		} else if len(results) == 0 {
			diagnostic.Status = "zero_results"
			successfulRequests++
		} else {
			diagnostic.Status = "ok"
			successfulRequests++
		}
		diagnostics = append(diagnostics, diagnostic)
	}

	type providerJob struct {
		name  string
		query string
		fn    func() ([]MetadataCandidate, error)
	}
	var jobs []providerJob

	if provider == "" || provider == "google_books" {
		googleQuery := query
		if mode == metadataSearchModeISBN && isbnQuery != "" {
			googleQuery = "isbn:" + isbnQuery
		}
		jobs = append(jobs, providerJob{
			name:  "google_books",
			query: googleQuery,
			fn:    func() ([]MetadataCandidate, error) { return searchGoogleBooks(googleQuery) },
		})
	}
	if provider == "" || provider == "open_library" {
		olQuery := query
		olMode := mode
		olISBN := isbnQuery
		jobs = append(jobs, providerJob{
			name:  "open_library",
			query: olQuery,
			fn: func() ([]MetadataCandidate, error) {
				if olMode == metadataSearchModeISBN && olISBN != "" {
					return searchOpenLibraryISBN(olISBN)
				}
				return searchOpenLibrary(olQuery)
			},
		})
	}
	if provider == "" || provider == "bookbrainz" {
		jobs = append(jobs, providerJob{
			name:  "bookbrainz",
			query: query,
			fn:    func() ([]MetadataCandidate, error) { return searchBookBrainz(query) },
		})
	}
	if provider == "" || provider == "library_of_congress" {
		jobs = append(jobs, providerJob{
			name:  "library_of_congress",
			query: query,
			fn:    func() ([]MetadataCandidate, error) { return searchLibraryOfCongress(query) },
		})
	}
	if provider == "" || provider == "wikidata" {
		jobs = append(jobs, providerJob{
			name:  "wikidata",
			query: query,
			fn:    func() ([]MetadataCandidate, error) { return searchWikidata(query) },
		})
	}
	if provider == "" || provider == "internet_archive" {
		jobs = append(jobs, providerJob{
			name:  "internet_archive",
			query: query,
			fn:    func() ([]MetadataCandidate, error) { return searchInternetArchive(query) },
		})
	}

	type providerOutcome struct {
		results []MetadataCandidate
		err     error
	}
	outcomes := make([]providerOutcome, len(jobs))
	var wg sync.WaitGroup
	for i, job := range jobs {
		wg.Add(1)
		go func(idx int, j providerJob) {
			defer wg.Done()
			res, err := j.fn()
			outcomes[idx] = providerOutcome{results: res, err: err}
		}(i, job)
	}
	wg.Wait()

	for i, job := range jobs {
		outcome := outcomes[i]
		recordProviderResult(job.name, job.query, outcome.results, outcome.err)
		if outcome.err == nil {
			candidates = append(candidates, outcome.results...)
		}
	}

	return candidates, successfulRequests > 0, diagnostics
}

func metadataDiagnosticsAllFailed(diagnostics []MetadataProviderDiagnostic) bool {
	if len(diagnostics) == 0 {
		return false
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.Status != "failed" {
			return false
		}
	}
	return true
}

func metadataDiagnosticsSummary(diagnostics []MetadataProviderDiagnostic) string {
	if len(diagnostics) == 0 {
		return "Metadata lookup returned no provider diagnostics."
	}

	failures := make([]string, 0, len(diagnostics))
	zeroResults := 0
	for _, diagnostic := range diagnostics {
		switch diagnostic.Status {
		case "failed":
			name := metadataProviderDisplayName(diagnostic.Provider)
			if diagnostic.Error != "" {
				failures = append(failures, fmt.Sprintf("%s: %s", name, diagnostic.Error))
			} else {
				failures = append(failures, fmt.Sprintf("%s failed", name))
			}
		case "zero_results":
			zeroResults++
		}
	}

	if len(failures) > 0 {
		if len(failures) > 3 {
			failures = append(failures[:3], fmt.Sprintf("%d more provider failures", len(failures)-3))
		}
		return "Metadata providers failed: " + strings.Join(failures, "; ")
	}
	if zeroResults == len(diagnostics) {
		return "Metadata providers responded but returned no results."
	}
	return "Metadata lookup returned no candidates."
}

func metadataProviderDisplayName(provider string) string {
	switch provider {
	case "google_books":
		return "Google Books"
	case "open_library":
		return "Open Library"
	case "bookbrainz":
		return "BookBrainz"
	case "library_of_congress":
		return "Library of Congress"
	case "wikidata":
		return "Wikidata"
	case "internet_archive":
		return "Internet Archive"
	case "cache":
		return "Cache"
	default:
		return humanizeKey(provider)
	}
}

func metadataSearchCacheKey(query, provider, mode string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "|" + normalizedMetadataSearchMode(mode) + "|" + normalizeMetadataSearchText(query)
}

func getCachedMetadataCandidates(key string) ([]MetadataCandidate, bool) {
	metadataSearchCache.Lock()
	defer metadataSearchCache.Unlock()

	entry, ok := metadataSearchCache.entries[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.ExpiresAt) {
		delete(metadataSearchCache.entries, key)
		return nil, false
	}
	return cloneMetadataCandidates(entry.Candidates), true
}

func setCachedMetadataCandidates(key string, candidates []MetadataCandidate) {
	now := time.Now()
	metadataSearchCache.Lock()
	defer metadataSearchCache.Unlock()

	if len(metadataSearchCache.entries) >= maxMetadataSearchCacheEntries {
		for k, entry := range metadataSearchCache.entries {
			if now.After(entry.ExpiresAt) {
				delete(metadataSearchCache.entries, k)
			}
		}
		if len(metadataSearchCache.entries) >= maxMetadataSearchCacheEntries {
			for k := range metadataSearchCache.entries {
				delete(metadataSearchCache.entries, k)
				if len(metadataSearchCache.entries) < maxMetadataSearchCacheEntries {
					break
				}
			}
		}
	}

	metadataSearchCache.entries[key] = metadataSearchCacheEntry{
		Candidates: cloneMetadataCandidates(candidates),
		ExpiresAt:  now.Add(metadataSearchCacheTTL),
	}
}

func cloneMetadataCandidates(candidates []MetadataCandidate) []MetadataCandidate {
	if candidates == nil {
		return nil
	}
	cloned := make([]MetadataCandidate, len(candidates))
	for i, candidate := range candidates {
		cloned[i] = candidate
		cloned[i].Authors = append([]string(nil), candidate.Authors...)
		cloned[i].Tags = append([]string(nil), candidate.Tags...)
		cloned[i].Genres = append([]string(nil), candidate.Genres...)
	}
	return cloned
}

func metadataCandidateTags(candidate MetadataCandidate) []string {
	return mergeMetadataTagLists(candidate.Tags, candidate.Genres)
}

func metadataCandidateKey(candidate MetadataCandidate) string {
	parts := []string{
		candidate.Provider,
		normalizeMetadataSearchText(candidate.Title),
		normalizeMetadataSearchText(strings.Join(candidate.Authors, " ")),
		normalizeMetadataSearchText(candidate.ISBN),
		normalizeMetadataSearchText(candidate.ASIN),
	}
	return strings.Join(parts, "|")
}

func providerMatchBonus(provider string) float64 {
	switch provider {
	case "google_books":
		return 6
	case "open_library":
		return 5
	case "bookbrainz":
		return 4.5
	case "library_of_congress":
		return 3.5
	case "wikidata":
		return 1.25
	case "internet_archive":
		return 1
	default:
		return 0
	}
}

func normalizeMetadataSearchText(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	replacements := strings.NewReplacer(
		".", " ",
		",", " ",
		"(", " ",
		")", " ",
		"[", " ",
		"]", " ",
		"{", " ",
		"}", " ",
		"-", " ",
		"_", " ",
		":", " ",
		";", " ",
		"/", " ",
		"\\", " ",
	)
	value = replacements.Replace(value)
	return strings.Join(strings.Fields(value), " ")
}

func scoreMetadataCandidate(query string, candidate MetadataCandidate) float64 {
	normalizedQuery := normalizeMetadataSearchText(query)
	if normalizedQuery == "" {
		return 0
	}

	score := 0.0
	title := normalizeMetadataSearchText(candidate.Title)
	authors := normalizeMetadataSearchText(strings.Join(candidate.Authors, " "))
	series := normalizeMetadataSearchText(candidate.Series)
	publisher := normalizeMetadataSearchText(candidate.Publisher)
	isbn := normalizeMetadataSearchText(candidate.ISBN)
	asin := normalizeMetadataSearchText(candidate.ASIN)
	description := normalizeMetadataSearchText(candidate.Description)
	queryTokens := strings.Fields(normalizedQuery)

	if isbn != "" {
		switch {
		case isbn == normalizedQuery:
			score += 100
		case strings.Contains(normalizedQuery, isbn):
			score += 90
		}
	}
	if asin != "" {
		switch {
		case asin == normalizedQuery:
			score += 75
		case strings.Contains(normalizedQuery, asin):
			score += 65
		}
	}

	if title != "" {
		switch {
		case title == normalizedQuery:
			score += 70
		case strings.Contains(title, normalizedQuery) || strings.Contains(normalizedQuery, title):
			score += 40
		}
	}

	if authors != "" {
		switch {
		case authors == normalizedQuery:
			score += 50
		case strings.Contains(authors, normalizedQuery) || strings.Contains(normalizedQuery, authors):
			score += 25
		}
	}

	if series != "" && strings.Contains(normalizedQuery, series) {
		score += 12
	}

	if publisher != "" && strings.Contains(normalizedQuery, publisher) {
		score += 8
	}

	if description != "" && strings.Contains(description, normalizedQuery) {
		score += 6
	}

	for _, token := range queryTokens {
		if len(token) < 3 {
			continue
		}
		if strings.Contains(title, token) {
			score += 6
		}
		if strings.Contains(authors, token) {
			score += 4
		}
		if strings.Contains(series, token) {
			score += 2
		}
		if strings.Contains(publisher, token) {
			score += 1.5
		}
		if strings.Contains(description, token) {
			score += 0.25
		}
	}

	return score
}

func scoreMetadataCandidateForFields(fields MetadataSearchFields, candidate MetadataCandidate) float64 {
	query := metadataFieldsQuery(fields)
	if strings.TrimSpace(fields.Query) != "" {
		return scoreMetadataCandidate(query, candidate)
	}

	score := 0.0
	titleScore, titleQuality, titleConflict := scoreIdentityField(fields.Title, candidate.Title, 82, 48, 34, 45)
	authorScore, authorQuality, authorConflict := scoreIdentityField(fields.Author, strings.Join(candidate.Authors, " "), 68, 40, 28, 40)
	seriesScore, _, seriesConflict := scoreIdentityField(fields.Series, candidate.Series, 14, 9, 6, 6)
	publisherScore, _, _ := scoreIdentityField(fields.Publisher, candidate.Publisher, 10, 6, 4, 0)
	score += titleScore + authorScore + seriesScore + publisherScore

	isbnScore, isbnQuality, isbnConflict := scoreISBNMatch(fields.ISBN, candidate.ISBN)
	score += isbnScore
	asinScore, asinQuality, asinConflict := scoreASINMatch(fields.ASIN, candidate.ASIN)
	score += asinScore

	if titleQuality >= 0.92 && authorQuality >= 0.92 {
		score += 38
	} else if titleQuality >= 0.65 && authorQuality >= 0.65 {
		score += 22
	}

	if isbnQuality >= 1 {
		switch {
		case titleQuality >= 0.65 && authorQuality >= 0.65:
			score += 42
		case titleConflict && authorConflict:
			score -= 95
		case titleConflict || authorConflict:
			score -= 38
		}
	}

	if isbnConflict {
		if titleQuality >= 0.85 && authorQuality >= 0.85 {
			score -= 25
		} else if titleQuality >= 0.65 && authorQuality >= 0.65 {
			score -= 40
		} else {
			score -= 70
		}
	}
	if asinQuality >= 1 && titleQuality >= 0.65 && authorQuality >= 0.65 {
		score += 28
	}
	if asinConflict {
		if titleQuality >= 0.85 && authorQuality >= 0.85 {
			score -= 18
		} else if titleQuality >= 0.65 && authorQuality >= 0.65 {
			score -= 28
		} else {
			score -= 52
		}
	}

	if titleConflict && authorConflict {
		score -= 80
	} else {
		if titleConflict {
			score -= 35
		}
		if authorConflict {
			score -= 32
		}
	}

	if seriesConflict && titleQuality < 0.65 {
		score -= 10
	}

	score += scoreDescriptionTokenOverlap(query, candidate.Description)
	return score
}

func scoreIdentityField(queryValue, candidateValue string, exactScore, containsScore, tokenScore, conflictPenalty float64) (float64, float64, bool) {
	query := normalizeMetadataSearchText(queryValue)
	candidate := normalizeMetadataSearchText(candidateValue)
	if query == "" || candidate == "" {
		return 0, 0, false
	}

	switch {
	case query == candidate:
		return exactScore, 1, false
	case strings.Contains(candidate, query) || strings.Contains(query, candidate):
		return containsScore, 0.78, false
	}

	quality := tokenOverlapQuality(query, candidate)
	if quality > 0 {
		return tokenScore * quality, quality, false
	}

	conflict := conflictPenalty > 0 && len(significantTokens(query)) > 0 && len(significantTokens(candidate)) > 0
	return -conflictPenalty, 0, conflict
}

func scoreISBNMatch(queryValue, candidateValue string) (float64, float64, bool) {
	query := normalizeISBN(queryValue)
	candidate := normalizeISBN(candidateValue)
	if query == "" || candidate == "" {
		return 0, 0, false
	}
	if query == candidate {
		return 130, 1, false
	}
	if len(query) >= 10 && len(candidate) >= 10 && (strings.Contains(query, candidate) || strings.Contains(candidate, query)) {
		return 82, 0.72, false
	}
	return -65, 0, true
}

func scoreASINMatch(queryValue, candidateValue string) (float64, float64, bool) {
	query := normalizeASIN(queryValue)
	candidate := normalizeASIN(candidateValue)
	if query == "" || candidate == "" {
		return 0, 0, false
	}
	if query == candidate {
		return 88, 1, false
	}
	return -48, 0, true
}

func normalizeASIN(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	var builder strings.Builder
	for _, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func normalizeISBN(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	var builder strings.Builder
	for _, r := range value {
		if (r >= '0' && r <= '9') || r == 'X' {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func significantTokens(value string) []string {
	tokens := strings.Fields(value)
	result := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if len(token) >= 3 {
			result = append(result, token)
		}
	}
	return result
}

func tokenOverlapQuality(query, candidate string) float64 {
	queryTokens := significantTokens(query)
	if len(queryTokens) == 0 {
		return 0
	}
	candidateTokens := significantTokens(candidate)
	if len(candidateTokens) == 0 {
		return 0
	}

	matches := 0
	for _, queryToken := range queryTokens {
		for _, candidateToken := range candidateTokens {
			if queryToken == candidateToken || strings.Contains(candidateToken, queryToken) || strings.Contains(queryToken, candidateToken) {
				matches++
				break
			}
		}
	}
	return float64(matches) / float64(len(queryTokens))
}

func scoreDescriptionTokenOverlap(query, description string) float64 {
	normalizedDescription := normalizeMetadataSearchText(description)
	if normalizedDescription == "" {
		return 0
	}
	score := 0.0
	for _, token := range significantTokens(normalizeMetadataSearchText(query)) {
		if strings.Contains(normalizedDescription, token) {
			score += 0.25
		}
	}
	if score > 6 {
		return 6
	}
	return score
}

// ApplyMetadataHandler applies metadata to a book
func ApplyMetadataHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var req struct {
		BookID         int64             `json:"book_id"`
		Metadata       MetadataCandidate `json:"metadata"`
		OverrideLocked bool              `json:"override_locked,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	allowed, err := canAccessBook(current, req.BookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	if err := applyMetadataCandidateToBookWithOptions(
		req.BookID,
		req.Metadata,
		true,
		req.OverrideLocked,
		current.ID,
	); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			errorResponse(w, http.StatusNotFound, "Book not found")
			return
		}
		errorResponse(w, http.StatusInternalServerError, "Failed to apply metadata")
		return
	}

	recordAppLog("info", "metadata", "Applied metadata manually", map[string]any{
		"book_id": req.BookID,
		"title":   req.Metadata.Title,
	})
	jsonResponse(w, http.StatusOK, map[string]string{"status": "applied"})
}

// searchGoogleBooks searches Google Books API
func searchGoogleBooks(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://www.googleapis.com/books/v1/volumes?q=%s&maxResults=5",
		url.QueryEscape(query))

	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("google books returned status %d", status)
		}
		return nil, err
	}

	var result GoogleBooksResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	candidates := []MetadataCandidate{}
	for _, item := range result.Items {
		// Scale Google Books' 0–5 star averageRating onto Cryptorum's 0–10 rating scale.
		scaledRating := item.VolumeInfo.AverageRating * 2
		if scaledRating > 10 {
			scaledRating = 10
		}
		candidate := MetadataCandidate{
			Provider:    "google_books",
			Title:       item.VolumeInfo.Title,
			Authors:     item.VolumeInfo.Authors,
			Series:      "", // Google Books doesn't provide series info
			Publisher:   item.VolumeInfo.Publisher,
			PubDate:     item.VolumeInfo.PublishedDate,
			Description: item.VolumeInfo.Description,
			PageCount:   item.VolumeInfo.PageCount,
			Language:    item.VolumeInfo.Language,
			Rating:      scaledRating,
			Tags:        item.VolumeInfo.Categories,
		}

		// Extract ISBN
		for _, id := range item.VolumeInfo.ISBN {
			if id.Type == "ISBN_13" {
				candidate.ISBN = id.Identifier
			} else if id.Type == "ISBN_10" && candidate.ISBN == "" {
				candidate.ISBN = id.Identifier
			}
			if strings.Contains(strings.ToLower(id.Type), "asin") && candidate.ASIN == "" {
				candidate.ASIN = normalizeASIN(id.Identifier)
			}
		}

		// Get cover URL
		if item.VolumeInfo.ImageLinks.Thumbnail != "" {
			candidate.CoverURL = strings.Replace(item.VolumeInfo.ImageLinks.Thumbnail, "http:", "https:", 1)
		}

		candidates = append(candidates, candidate)
	}

	return candidates, nil
}

// searchOpenLibrary searches Open Library API
func searchOpenLibrary(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://openlibrary.org/search.json?q=%s&limit=5",
		url.QueryEscape(query))
	return searchOpenLibraryURL(apiURL)
}

func searchOpenLibraryISBN(isbn string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://openlibrary.org/search.json?isbn=%s&limit=5",
		url.QueryEscape(isbn))
	return searchOpenLibraryURL(apiURL)
}

func searchOpenLibraryURL(apiURL string) ([]MetadataCandidate, error) {
	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("open library returned status %d", status)
		}
		return nil, err
	}

	var result struct {
		Docs []OpenLibraryResponse `json:"docs"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	candidates := []MetadataCandidate{}
	for _, doc := range result.Docs {
		pubDate := string(doc.PublishDate)
		if pubDate == "" && doc.FirstPublishYear > 0 {
			pubDate = strconv.Itoa(doc.FirstPublishYear)
		}
		pageCount := doc.NumberOfPages
		if pageCount == 0 {
			pageCount = doc.NumberOfPagesMedian
		}
		candidate := MetadataCandidate{
			Provider:  "open_library",
			Title:     doc.Title,
			PubDate:   pubDate,
			PageCount: pageCount,
		}

		// Extract authors
		for _, author := range doc.Authors {
			candidate.Authors = append(candidate.Authors, author.Name)
		}
		if len(candidate.Authors) == 0 && len(doc.AuthorName) > 0 {
			candidate.Authors = append(candidate.Authors, doc.AuthorName...)
		}

		// Extract publisher
		if len(doc.Publishers) > 0 {
			candidate.Publisher = doc.Publishers[0].Name
		} else if len(doc.Publisher) > 0 {
			candidate.Publisher = doc.Publisher[0]
		}

		// Extract ISBN
		if len(doc.ISBN13) > 0 {
			candidate.ISBN = doc.ISBN13[0]
		} else if len(doc.ISBN10) > 0 {
			candidate.ISBN = doc.ISBN10[0]
		} else {
			candidate.ISBN = preferredMetadataISBN(doc.ISBN)
		}
		if len(doc.Amazon) > 0 {
			candidate.ASIN = normalizeASIN(doc.Amazon[0])
		}

		// Get cover URL
		if len(doc.Covers) > 0 {
			candidate.CoverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", doc.Covers[0])
		} else if doc.CoverID > 0 {
			candidate.CoverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", doc.CoverID)
		}

		candidates = append(candidates, candidate)
	}

	return candidates, nil
}

func preferredMetadataISBN(values []string) string {
	var first string
	for _, value := range values {
		normalized := normalizeISBN(value)
		if normalized == "" {
			continue
		}
		if first == "" {
			first = normalized
		}
		if len(normalized) == 13 {
			return normalized
		}
	}
	return first
}

func searchBookBrainz(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://bookbrainz.org/search?from=0&q=%s&size=8", url.QueryEscape(query))
	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("bookbrainz returned status %d", status)
		}
		return nil, err
	}

	lines := htmlToLines(string(body))
	candidates := []MetadataCandidate{}
	seen := map[string]struct{}{}
	for _, line := range lines {
		cols := splitTableColumns(line)
		if len(cols) < 2 {
			continue
		}
		entityType := strings.ToLower(strings.TrimSpace(cols[0]))
		if !isBookBrainzEntityType(entityType) {
			continue
		}

		title, authors := parseBookBrainzSearchColumns(entityType, cols)
		if title == "" && len(authors) == 0 {
			continue
		}

		candidate := MetadataCandidate{
			Provider: "bookbrainz",
			Title:    title,
			Authors:  authors,
		}
		key := metadataCandidateKey(candidate)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		candidates = append(candidates, candidate)
	}

	return candidates, nil
}

func searchLibraryOfCongress(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://www.loc.gov/search/?fo=json&c=8&q=%s", url.QueryEscape(query))
	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("library of congress returned status %d", status)
		}
		return nil, err
	}

	var result struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	candidates := []MetadataCandidate{}
	for _, item := range result.Results {
		candidate := MetadataCandidate{
			Provider:    "library_of_congress",
			Title:       firstStringFromAny(item["title"]),
			Description: firstStringFromAny(item["description"]),
			Publisher:   firstStringFromAny(item["publisher"]),
			PubDate:     firstStringFromAny(item["date"]),
			CoverURL:    firstStringFromAny(item["image_url"]),
		}
		candidate.Authors = firstStringSliceFromAny(item["creator"])
		if len(candidate.Authors) == 0 {
			candidate.Authors = firstStringSliceFromAny(item["contributor"])
		}
		candidate.ISBN = firstStringFromAny(item["isbn"])
		if candidate.Title != "" {
			candidates = append(candidates, candidate)
		}
	}

	return candidates, nil
}

func searchWikidata(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://www.wikidata.org/w/api.php?action=wbsearchentities&search=%s&language=en&limit=8&format=json&type=item", url.QueryEscape(query))
	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("wikidata returned status %d", status)
		}
		return nil, err
	}

	var search struct {
		Search []struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"search"`
	}
	if err := json.Unmarshal(body, &search); err != nil {
		return nil, err
	}

	candidates := []MetadataCandidate{}
	for _, item := range search.Search {
		if item.ID == "" {
			continue
		}
		entityURL := fmt.Sprintf("https://www.wikidata.org/wiki/Special:EntityData/%s.json", url.PathEscape(item.ID))
		entityBody, _, err := metadataHTTPGet(context.Background(), entityURL)
		if err != nil {
			continue
		}

		var entityData struct {
			Entities map[string]struct {
				Labels map[string]struct {
					Value string `json:"value"`
				} `json:"labels"`
				Descriptions map[string]struct {
					Value string `json:"value"`
				} `json:"descriptions"`
				Claims map[string][]struct {
					Mainsnak struct {
						Datavalue struct {
							Value any `json:"value"`
						} `json:"datavalue"`
					} `json:"mainsnak"`
				} `json:"claims"`
			} `json:"entities"`
		}
		if err := json.Unmarshal(entityBody, &entityData); err != nil {
			continue
		}

		entity := entityData.Entities[item.ID]
		candidate := MetadataCandidate{
			Provider:    "wikidata",
			Title:       firstEntityLabel(entity.Labels),
			Description: firstEntityDescription(entity.Descriptions),
		}
		if candidate.Title == "" {
			candidate.Title = item.Label
		}
		extractWikidataIdentifiers(&candidate, entity.Claims)
		if candidate.Title != "" {
			candidates = append(candidates, candidate)
		}
	}

	return candidates, nil
}

func searchInternetArchive(query string) ([]MetadataCandidate, error) {
	apiURL := fmt.Sprintf("https://archive.org/advancedsearch.php?q=%s&fl[]=identifier&fl[]=title&fl[]=creator&fl[]=publisher&fl[]=date&fl[]=isbn&fl[]=language&fl[]=description&rows=8&page=1&output=json", url.QueryEscape(query))
	body, status, err := metadataHTTPGet(context.Background(), apiURL)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("internet archive returned status %d", status)
		}
		return nil, err
	}

	var result struct {
		Response struct {
			Docs []map[string]any `json:"docs"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	candidates := []MetadataCandidate{}
	for _, doc := range result.Response.Docs {
		candidate := MetadataCandidate{
			Provider:    "internet_archive",
			Title:       firstStringFromAny(doc["title"]),
			Publisher:   firstStringFromAny(doc["publisher"]),
			PubDate:     firstStringFromAny(doc["date"]),
			Description: firstStringFromAny(doc["description"]),
		}
		candidate.Authors = firstStringSliceFromAny(doc["creator"])
		if len(candidate.Authors) == 0 {
			candidate.Authors = firstStringSliceFromAny(doc["author"])
		}
		candidate.ISBN = firstStringFromAny(doc["isbn"])
		candidate.ASIN = firstStringFromAny(doc["asin"])
		if candidate.ASIN != "" {
			candidate.ASIN = normalizeASIN(candidate.ASIN)
		}
		if identifier := firstStringFromAny(doc["identifier"]); identifier != "" {
			candidate.CoverURL = fmt.Sprintf("https://archive.org/services/img/%s", url.PathEscape(identifier))
		}
		if candidate.Title != "" {
			candidates = append(candidates, candidate)
		}
	}

	return candidates, nil
}

var htmlToLinesReplacements = []struct {
	pattern *regexp.Regexp
	value   string
}{
	{regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`), " "},
	{regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`), " "},
	{regexp.MustCompile(`(?i)</(td|th)>`), " | "},
	{regexp.MustCompile(`(?i)</(p|div|li|tr|h[1-6]|dt|dd|br|table|section|article|header|footer|ul|ol)>`), "\n"},
	{regexp.MustCompile(`(?i)<br\s*/?>`), "\n"},
	{regexp.MustCompile(`(?s)<[^>]+>`), " "},
}

func htmlToLines(raw string) []string {
	for _, replacement := range htmlToLinesReplacements {
		raw = replacement.pattern.ReplaceAllString(raw, replacement.value)
	}
	raw = html.UnescapeString(raw)
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return cleaned
}

func splitTableColumns(line string) []string {
	parts := strings.Split(line, "|")
	cols := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			cols = append(cols, trimmed)
		}
	}
	return cols
}

func isBookBrainzEntityType(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "edition", "work", "edition group", "author", "series", "publisher":
		return true
	default:
		return false
	}
}

func parseBookBrainzSearchColumns(entityType string, cols []string) (string, []string) {
	name := strings.TrimSpace(cols[1])
	aliases := ""
	if len(cols) > 2 {
		aliases = strings.TrimSpace(cols[2])
	}

	title := name
	var authors []string
	if strings.EqualFold(entityType, "author") {
		authors = []string{name}
		return title, authors
	}

	if titlePart, authorPart, ok := splitTitleAndAuthor(name); ok {
		title = titlePart
		authors = splitCandidateAuthors(authorPart)
	}
	if len(authors) == 0 && aliases != "" {
		if _, aliasAuthors, ok := splitTitleAndAuthor(aliases); ok && len(aliasAuthors) > 0 {
			authors = splitCandidateAuthors(aliasAuthors)
		}
	}

	return title, authors
}

func splitTitleAndAuthor(value string) (string, string, bool) {
	separators := []string{" — ", " - ", " | "}
	for _, sep := range separators {
		if parts := strings.SplitN(value, sep, 2); len(parts) == 2 {
			left := strings.TrimSpace(parts[0])
			right := strings.TrimSpace(parts[1])
			if left != "" && right != "" {
				return left, right, true
			}
		}
	}
	return "", "", false
}

func splitCandidateAuthors(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '&'
	})
	authors := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			authors = append(authors, trimmed)
		}
	}
	return authors
}

func firstStringFromAny(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		for _, item := range v {
			if s := firstStringFromAny(item); s != "" {
				return s
			}
		}
	case []string:
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstStringSliceFromAny(value any) []string {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil
		}
		return splitCandidateAuthors(v)
	case []any:
		var result []string
		for _, item := range v {
			if s := firstStringFromAny(item); s != "" {
				result = append(result, s)
			}
		}
		return result
	case []string:
		var result []string
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				result = append(result, s)
			}
		}
		return result
	}
	return nil
}

func firstEntityLabel(labels map[string]struct {
	Value string `json:"value"`
}) string {
	if label, ok := labels["en"]; ok && strings.TrimSpace(label.Value) != "" {
		return strings.TrimSpace(label.Value)
	}
	for _, label := range labels {
		if strings.TrimSpace(label.Value) != "" {
			return strings.TrimSpace(label.Value)
		}
	}
	return ""
}

func firstEntityDescription(descriptions map[string]struct {
	Value string `json:"value"`
}) string {
	if description, ok := descriptions["en"]; ok && strings.TrimSpace(description.Value) != "" {
		return strings.TrimSpace(description.Value)
	}
	for _, description := range descriptions {
		if strings.TrimSpace(description.Value) != "" {
			return strings.TrimSpace(description.Value)
		}
	}
	return ""
}

func extractWikidataIdentifiers(candidate *MetadataCandidate, claims map[string][]struct {
	Mainsnak struct {
		Datavalue struct {
			Value any `json:"value"`
		} `json:"datavalue"`
	} `json:"mainsnak"`
}) {
	for claimID, claimList := range claims {
		for _, claim := range claimList {
			value := firstStringFromAny(claim.Mainsnak.Datavalue.Value)
			if value == "" {
				continue
			}
			switch claimID {
			case "P212", "P957":
				if candidate.ISBN == "" {
					candidate.ISBN = value
				}
			case "P5745":
				if candidate.ASIN == "" {
					candidate.ASIN = normalizeASIN(value)
				}
			case "P18":
				if candidate.CoverURL == "" {
					candidate.CoverURL = fmt.Sprintf("https://commons.wikimedia.org/wiki/Special:FilePath/%s", url.PathEscape(value))
				}
			}
		}
	}
}

func isPublicExternalIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	// Also block carrier-grade NAT (100.64.0.0/10) and benchmark/documentation ranges.
	if addr.Is4() {
		b := addr.As4()
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return false
		}
		if b[0] == 0 {
			return false
		}
	}
	return true
}

func validateExternalCoverURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid cover URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("cover URL scheme must be http or https")
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return nil, fmt.Errorf("cover URL host is required")
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, fmt.Errorf("cover URL host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicExternalIP(ip) {
		return nil, fmt.Errorf("cover URL IP is not allowed")
	}
	return parsed, nil
}

func newSafeCoverHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for cover host")
			}
			var allowedIP net.IP
			for _, ipAddr := range ips {
				if !isPublicExternalIP(ipAddr.IP) {
					return nil, fmt.Errorf("cover download blocked for non-public IP address")
				}
				if allowedIP == nil {
					allowedIP = ipAddr.IP
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(allowedIP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many cover download redirects")
			}
			if _, err := validateExternalCoverURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

// downloadCover downloads a cover image for a book
func downloadCover(bookID int64, coverURL string, overrideLocked bool, actorUserID int64) error {
	preflight, exists, err := metaprotection.LoadSnapshot(appDB.DB, bookID)
	if err != nil {
		return err
	}
	if exists && !overrideLocked {
		libraryProtected, err := metaprotection.LibraryProtectionEnabled(appDB.DB, bookID)
		if err != nil {
			return err
		}
		locked := metaprotection.ParseLocked(preflight.LockedFields)
		if libraryProtected || locked[metaprotection.FieldCover] || preflight.CoverSource == "custom" {
			return nil
		}
	}

	if _, err := validateExternalCoverURL(coverURL); err != nil {
		return err
	}

	client := newSafeCoverHTTPClient()
	resp, err := client.Get(coverURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("cover download failed with status %d", resp.StatusCode)
	}

	const maxCoverBytes = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxCoverBytes {
		return fmt.Errorf("cover image exceeds 16 MB limit")
	}

	settings := covers.LoadSettings(appDB.DB)
	processed, err := covers.ProcessCover(data, settings)
	if err != nil || len(processed) == 0 {
		processed = data
	}

	tx, err := appDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	current, exists, err := metaprotection.LoadSnapshot(tx, bookID)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("book metadata not found")
	}
	if !overrideLocked {
		libraryProtected, err := metaprotection.LibraryProtectionEnabled(tx, bookID)
		if err != nil {
			return err
		}
		locked := metaprotection.ParseLocked(current.LockedFields)
		if libraryProtected || locked[metaprotection.FieldCover] || current.CoverSource == "custom" {
			return nil
		}
	}

	coverPath, err := covers.SaveCoverBytes(appConfig.GetCoversPath(), bookID, processed)
	if err != nil {
		return err
	}
	if err := metaprotection.RecordRevision(
		tx,
		current,
		[]string{metaprotection.FieldCover},
		"provider_apply",
		actorUserID,
	); err != nil {
		return err
	}

	now := time.Now().Unix()
	lockedFields := metaprotection.MergeLocked(current.LockedFields, metaprotection.FieldCover)
	_, err = tx.Exec(`
		UPDATE book_metadata
		SET cover_path = ?, cover_source = 'provider', cover_updated_on = ?,
		    locked_fields = ?, metadata_updated_at = ?
		WHERE book_id = ?
	`, coverPath, now, lockedFields, now, bookID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if current.CoverPath != "" && current.CoverPath != coverPath {
		_ = os.Remove(current.CoverPath)
	}
	invalidateCoverThumbs(bookID)
	return nil
}

// RegenerateBookCoverHandler re-extracts and regenerates a cover from the book's source file.
func RegenerateBookCoverHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	bookID := chi.URLParam(r, "bookID")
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
		ComicSpreadFallback *string `json:"comic_spread_fallback"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
			errorResponse(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}
	if req.ComicSpreadFallback != nil {
		if err := updateBookComicSpreadFallback(bookIDInt, current.ID, *req.ComicSpreadFallback); err != nil {
			slog.Error("Failed to save comic spread fallback override", "bookID", bookIDInt, "error", err)
			errorResponse(w, http.StatusInternalServerError, "Failed to save cover preference")
			return
		}
	}

	var filePath string
	if err := appDB.QueryRow(`SELECT path FROM book_file WHERE book_id = ? AND missing_at IS NULL ORDER BY id ASC LIMIT 1`, bookIDInt).Scan(&filePath); err != nil {
		errorResponse(w, http.StatusNotFound, "Book file not found")
		return
	}

	filePath = translateHostPathToContainerPath(filePath)

	meta, err := metadata.ExtractWithOptions(filePath, metadata.ExtractOptions{
		ComicSpreadFallbackSide: resolveBookComicSpreadFallback(bookIDInt),
	})
	if err != nil || meta == nil || len(meta.CoverData) == 0 {
		errorResponse(w, http.StatusNotFound, "No cover could be extracted from the source file")
		return
	}

	settings := covers.LoadSettings(appDB.DB)
	processed, err := covers.ProcessCover(meta.CoverData, settings)
	if err != nil || len(processed) == 0 {
		processed = meta.CoverData
	}

	coverPath, err := covers.SaveCoverBytes(appConfig.GetCoversPath(), bookIDInt, processed)
	if err != nil || coverPath == "" {
		slog.Error("Failed to save regenerated cover", "bookID", bookIDInt, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to regenerate cover")
		return
	}

	var previousPath string
	_ = appDB.QueryRow(`SELECT COALESCE(cover_path, '') FROM book_metadata WHERE book_id = ?`, bookIDInt).Scan(&previousPath)

	now := time.Now().Unix()
	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start cover update")
		return
	}
	defer tx.Rollback()
	currentMetadata, metadataExists, err := metaprotection.LoadSnapshot(tx, bookIDInt)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load cover metadata")
		return
	}
	if metadataExists {
		if err := metaprotection.RecordRevision(tx, currentMetadata, []string{metaprotection.FieldCover}, "manual_cover_regeneration", current.ID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to record cover revision")
			return
		}
	}
	lockedFields := metaprotection.MergeLocked(currentMetadata.LockedFields, metaprotection.FieldCover)
	_, err = tx.Exec(`
		INSERT INTO book_metadata (book_id, cover_path, cover_source, cover_updated_on, authors, genres, locked_fields, metadata_updated_at, owner_user_id)
		VALUES (?, ?, 'regenerated', ?, '[]', '[]', ?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET
			cover_path = excluded.cover_path,
			cover_source = excluded.cover_source,
			cover_updated_on = excluded.cover_updated_on,
			locked_fields = excluded.locked_fields,
			metadata_updated_at = excluded.metadata_updated_at,
			owner_user_id = excluded.owner_user_id
	`, bookIDInt, coverPath, now, lockedFields, now, current.ID)
	if err != nil {
		slog.Error("Failed to update regenerated cover path", "bookID", bookIDInt, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to update cover metadata")
		return
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit cover update")
		return
	}

	if previousPath != "" && previousPath != coverPath {
		_ = os.Remove(previousPath)
	}
	invalidateCoverThumbs(bookIDInt)

	recordAppLog("info", "covers", "Regenerated book cover", map[string]any{
		"book_id": bookIDInt,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"status":           "regenerated",
		"cover_path":       coverPath,
		"cover_source":     "regenerated",
		"cover_updated_on": now,
	})
}

// UploadBookCoverHandler stores a user-selected custom cover image for a book.
func UploadBookCoverHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	bookID := chi.URLParam(r, "bookID")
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

	const maxCoverUploadBytes = 16 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxCoverUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(maxCoverUploadBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			errorResponse(w, http.StatusRequestEntityTooLarge, "Cover upload must be under 16 MB")
			return
		}
		errorResponse(w, http.StatusBadRequest, "Cover upload must be a multipart image under 16 MB")
		return
	}
	file, header, err := r.FormFile("cover")
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Missing cover image")
		return
	}
	defer file.Close()

	contentType := strings.ToLower(strings.TrimSpace(header.Header.Get("Content-Type")))
	if !strings.HasPrefix(contentType, "image/") || strings.Contains(contentType, "svg") {
		errorResponse(w, http.StatusBadRequest, "Cover file must be a raster image (JPEG, PNG, GIF, or WebP)")
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, maxCoverUploadBytes+1))
	if err != nil || len(data) == 0 {
		errorResponse(w, http.StatusBadRequest, "Failed to read cover image")
		return
	}
	if len(data) > maxCoverUploadBytes {
		errorResponse(w, http.StatusRequestEntityTooLarge, "Cover image must be under 16 MB")
		return
	}

	settings := covers.LoadSettings(appDB.DB)
	processed, err := covers.ProcessCover(data, settings)
	if err != nil || len(processed) == 0 {
		processed = data
	}

	coverPath, err := covers.SaveCoverBytes(appConfig.GetCoversPath(), bookIDInt, processed)
	if err != nil || coverPath == "" {
		if err != nil && strings.Contains(err.Error(), "unsupported cover image data") {
			errorResponse(w, http.StatusBadRequest, "Cover file must be a valid JPEG, PNG, GIF, or WebP image")
			return
		}
		slog.Error("Failed to save custom cover", "bookID", bookIDInt, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to save custom cover")
		return
	}

	var previousPath string
	_ = appDB.QueryRow(`SELECT COALESCE(cover_path, '') FROM book_metadata WHERE book_id = ?`, bookIDInt).Scan(&previousPath)

	now := time.Now().Unix()
	tx, err := appDB.Begin()
	if err != nil {
		_ = os.Remove(coverPath)
		errorResponse(w, http.StatusInternalServerError, "Failed to start custom cover update")
		return
	}
	defer tx.Rollback()
	currentMetadata, metadataExists, err := metaprotection.LoadSnapshot(tx, bookIDInt)
	if err != nil {
		_ = os.Remove(coverPath)
		errorResponse(w, http.StatusInternalServerError, "Failed to load cover metadata")
		return
	}
	if metadataExists {
		if err := metaprotection.RecordRevision(tx, currentMetadata, []string{metaprotection.FieldCover}, "custom_cover", current.ID); err != nil {
			_ = os.Remove(coverPath)
			errorResponse(w, http.StatusInternalServerError, "Failed to record cover revision")
			return
		}
	}
	lockedFields := metaprotection.MergeLocked(currentMetadata.LockedFields, metaprotection.FieldCover)
	_, err = tx.Exec(`
		INSERT INTO book_metadata (book_id, cover_path, cover_source, cover_updated_on, authors, genres, locked_fields, metadata_updated_at, owner_user_id)
		VALUES (?, ?, 'custom', ?, '[]', '[]', ?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET
			cover_path = excluded.cover_path,
			cover_source = excluded.cover_source,
			cover_updated_on = excluded.cover_updated_on,
			locked_fields = excluded.locked_fields,
			metadata_updated_at = excluded.metadata_updated_at,
			owner_user_id = excluded.owner_user_id
	`, bookIDInt, coverPath, now, lockedFields, now, current.ID)
	if err != nil {
		_ = os.Remove(coverPath)
		slog.Error("Failed to update custom cover metadata", "bookID", bookIDInt, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to update cover metadata")
		return
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(coverPath)
		errorResponse(w, http.StatusInternalServerError, "Failed to commit custom cover update")
		return
	}

	if previousPath != "" && previousPath != coverPath {
		_ = os.Remove(previousPath)
	}
	invalidateCoverThumbs(bookIDInt)

	recordAppLog("info", "covers", "Uploaded custom book cover", map[string]any{
		"book_id": bookIDInt,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"status":           "uploaded",
		"cover_path":       coverPath,
		"cover_source":     "custom",
		"cover_updated_on": now,
	})
}

// ResetBookCoverHandler removes a custom cover and restores the source-derived cover when available.
func ResetBookCoverHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	bookID := chi.URLParam(r, "bookID")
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

	var previousPath, previousSource string
	_ = appDB.QueryRow(`SELECT COALESCE(cover_path, ''), COALESCE(cover_source, '') FROM book_metadata WHERE book_id = ?`, bookIDInt).Scan(&previousPath, &previousSource)

	sourceCover, err := extractSourceCoverBytes(bookIDInt)
	if err != nil {
		slog.Warn("Failed to extract source cover for reset", "bookID", bookIDInt, "error", err)
	}
	var restoredPath string
	if len(sourceCover) > 0 {
		restoredPath, _ = covers.SaveCoverBytes(appConfig.GetCoversPath(), bookIDInt, sourceCover)
	}

	now := time.Now().Unix()
	tx, txErr := appDB.Begin()
	if txErr != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start cover reset")
		return
	}
	defer tx.Rollback()
	currentMetadata, metadataExists, txErr := metaprotection.LoadSnapshot(tx, bookIDInt)
	if txErr != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load cover metadata")
		return
	}
	if metadataExists {
		if txErr := metaprotection.RecordRevision(tx, currentMetadata, []string{metaprotection.FieldCover}, "reset_cover", current.ID); txErr != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to record cover revision")
			return
		}
	}
	lockedFields := metaprotection.RemoveLocked(currentMetadata.LockedFields, metaprotection.FieldCover)
	if restoredPath != "" {
		_, err = tx.Exec(`
			INSERT INTO book_metadata (book_id, cover_path, cover_source, cover_updated_on, authors, genres, locked_fields, metadata_updated_at, owner_user_id)
			VALUES (?, ?, '', ?, '[]', '[]', ?, ?, ?)
			ON CONFLICT(book_id) DO UPDATE SET
				cover_path = excluded.cover_path,
				cover_source = excluded.cover_source,
				cover_updated_on = excluded.cover_updated_on,
				locked_fields = excluded.locked_fields,
				metadata_updated_at = excluded.metadata_updated_at,
				owner_user_id = excluded.owner_user_id
		`, bookIDInt, restoredPath, now, lockedFields, now, current.ID)
	} else {
		_, err = tx.Exec(`
			UPDATE book_metadata
			SET cover_path = '', cover_source = '', cover_updated_on = ?,
			    locked_fields = ?, metadata_updated_at = ?
			WHERE book_id = ?
		`, now, lockedFields, now, bookIDInt)
	}
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to reset cover")
		return
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit cover reset")
		return
	}

	if previousPath != "" && previousPath != restoredPath {
		_ = os.Remove(previousPath)
	}
	invalidateCoverThumbs(bookIDInt)

	recordAppLog("info", "covers", "Reset custom book cover", map[string]any{
		"book_id": bookIDInt,
	})
	jsonResponse(w, http.StatusOK, map[string]any{
		"status":           "reset",
		"cover_path":       restoredPath,
		"cover_source":     "",
		"cover_updated_on": now,
	})
}

// PreviewSourceCoverHandler returns the cover embedded in the book file without saving it.
func PreviewSourceCoverHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	bookID := chi.URLParam(r, "bookID")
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

	data, err := extractSourceCoverBytes(bookIDInt)
	if err != nil {
		slog.Warn("Failed to extract source cover preview", "bookID", bookIDInt, "error", err)
		errorResponse(w, http.StatusInternalServerError, "Failed to extract source cover")
		return
	}
	if len(data) == 0 {
		errorResponse(w, http.StatusNotFound, "No source cover found")
		return
	}

	contentType := http.DetectContentType(data)
	if !strings.HasPrefix(contentType, "image/") {
		contentType = "image/jpeg"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func extractSourceCoverBytes(bookID int64) ([]byte, error) {
	var sourcePath string
	_ = appDB.QueryRow(`
		SELECT path FROM book_file
		WHERE book_id = ? AND missing_at IS NULL
		ORDER BY id
		LIMIT 1
	`, bookID).Scan(&sourcePath)
	sourcePath = translateHostPathToContainerPath(sourcePath)
	if strings.TrimSpace(sourcePath) == "" {
		return nil, nil
	}

	meta, err := metadata.ExtractWithOptions(sourcePath, metadata.ExtractOptions{
		ComicSpreadFallbackSide: resolveBookComicSpreadFallback(bookID),
	})
	if err != nil || meta == nil || len(meta.CoverData) == 0 {
		if err != nil {
			slog.Warn("Failed to extract source cover", "bookID", bookID, "path", sourcePath, "error", err)
		}
		return nil, nil
	}

	settings := covers.LoadSettings(appDB.DB)
	processed, processErr := covers.ProcessCover(meta.CoverData, settings)
	if processErr != nil || len(processed) == 0 {
		return meta.CoverData, nil
	}
	return processed, nil
}

func updateBookComicSpreadFallback(bookID, ownerUserID int64, value string) error {
	normalized := coverprefs.NormalizeComicSpreadFallback(value, true)
	_, err := appDB.Exec(`
		INSERT INTO book_metadata (book_id, comic_spread_fallback, authors, genres, locked_fields, owner_user_id)
		VALUES (?, ?, '[]', '[]', '[]', ?)
		ON CONFLICT(book_id) DO UPDATE SET
			comic_spread_fallback = excluded.comic_spread_fallback
	`, bookID, normalized, ownerUserID)
	return err
}

func resolveBookComicSpreadFallback(bookID int64) string {
	settings := covers.LoadSettings(appDB.DB)
	bookValue := coverprefs.ComicSpreadFallbackInherit
	libraryValue := coverprefs.ComicSpreadFallbackInherit
	_ = appDB.QueryRow(`
		SELECT COALESCE(bm.comic_spread_fallback, ?), COALESCE(l.comic_spread_fallback, ?)
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		WHERE b.id = ?
	`, coverprefs.ComicSpreadFallbackInherit, coverprefs.ComicSpreadFallbackInherit, bookID).Scan(&bookValue, &libraryValue)
	return coverprefs.ResolveComicSpreadFallback(bookValue, libraryValue, settings.ComicSpreadFallback)
}

// LockMetadataFieldHandler locks a metadata field
func LockMetadataFieldHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var req struct {
		BookID int64    `json:"book_id"`
		Fields []string `json:"fields"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	allowed, err := canAccessBook(current, req.BookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	fields := metaprotection.NormalizeFields(req.Fields)
	if len(fields) == 0 {
		errorResponse(w, http.StatusBadRequest, "No valid metadata fields supplied")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start metadata protection update")
		return
	}
	defer tx.Rollback()
	snapshot, exists, err := metaprotection.LoadSnapshot(tx, req.BookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load book metadata")
		return
	}
	if !exists {
		if _, err = tx.Exec(`
			INSERT INTO book_metadata (book_id, authors, genres, tags, locked_fields, owner_user_id)
			VALUES (?, '[]', '[]', '[]', '[]', ?)
		`, req.BookID, current.ID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to initialize book metadata")
			return
		}
	}
	lockedFields := metaprotection.MergeLocked(snapshot.LockedFields, fields...)
	_, err = tx.Exec(`
		UPDATE book_metadata SET locked_fields = ?, metadata_updated_at = ? WHERE book_id = ?
	`, lockedFields, time.Now().Unix(), req.BookID)

	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to lock fields")
		return
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to commit metadata protection update")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{
		"status":        "locked",
		"locked_fields": metaprotection.NormalizeFields(parseMetadataJSONList(lockedFields)),
	})
}

// UnlockMetadataFieldHandler unlocks a metadata field
func UnlockMetadataFieldHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var req struct {
		BookID int64    `json:"book_id"`
		Fields []string `json:"fields"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	allowed, err := canAccessBook(current, req.BookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	fields := metaprotection.NormalizeFields(req.Fields)
	if len(fields) == 0 {
		errorResponse(w, http.StatusBadRequest, "No valid metadata fields supplied")
		return
	}

	snapshot, exists, err := metaprotection.LoadSnapshot(appDB.DB, req.BookID)
	if err != nil || !exists {
		errorResponse(w, http.StatusNotFound, "Book metadata not found")
		return
	}
	lockedFields := metaprotection.RemoveLocked(snapshot.LockedFields, fields...)
	_, err = appDB.Exec(`
		UPDATE book_metadata SET locked_fields = ?, metadata_updated_at = ? WHERE book_id = ?
	`, lockedFields, time.Now().Unix(), req.BookID)

	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to unlock fields")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{
		"status":        "unlocked",
		"locked_fields": metaprotection.NormalizeFields(parseMetadataJSONList(lockedFields)),
	})
}

// TriggerScanHandler triggers a library scan
func TriggerScanHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	rows, err := appDB.Query(`
		SELECT l.id
		FROM library l
		WHERE `+ownerClause+`
		ORDER BY l.name
	`, ownerArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch libraries")
		return
	}

	libraryIDs := []int64{}
	for rows.Next() {
		var libraryID int64
		if err := rows.Scan(&libraryID); err != nil {
			continue
		}
		libraryIDs = append(libraryIDs, libraryID)
	}
	readErr := rows.Err()
	rows.Close()
	if readErr != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to read libraries")
		return
	}

	queuedJobs := []int64{}
	queuedLibraryIDs := []int64{}
	existingJobs := []int64{}
	existingLibraryIDs := []int64{}
	skipped := 0
	for _, libraryID := range libraryIDs {
		pathRows, err := appDB.Query(`SELECT path FROM library_path WHERE library_id = ?`, libraryID)
		if err != nil {
			slog.Warn("Failed to fetch library paths for scan", "library_id", libraryID, "error", err)
			skipped++
			continue
		}
		paths := []string{}
		for pathRows.Next() {
			var path string
			if err := pathRows.Scan(&path); err == nil {
				paths = append(paths, path)
			}
		}
		pathRows.Close()
		if err := pathRows.Err(); err != nil {
			slog.Warn("Failed to read library paths for scan", "library_id", libraryID, "error", err)
			skipped++
			continue
		}
		if len(paths) == 0 {
			skipped++
			continue
		}

		jobID, queued, existing, err := queueLibraryScanWithWorker(libraryID, paths, false)
		if err != nil {
			slog.Warn("Failed to queue library scan", "library_id", libraryID, "error", err)
			skipped++
			continue
		}
		if queued {
			queuedJobs = append(queuedJobs, jobID)
			queuedLibraryIDs = append(queuedLibraryIDs, libraryID)
		} else if existing {
			existingJobs = append(existingJobs, jobID)
			existingLibraryIDs = append(existingLibraryIDs, libraryID)
		} else {
			skipped++
		}
	}

	if len(queuedJobs) > 0 {
		go func() {
			// Let clients observe the full queued batch before the worker starts draining fast scans.
			time.Sleep(750 * time.Millisecond)
			signalLibraryScanWorker()
		}()
	}

	jsonResponse(w, http.StatusOK, map[string]any{
		"status":               "scanning",
		"library_count":        len(libraryIDs),
		"queued_jobs":          queuedJobs,
		"queued_library_ids":   queuedLibraryIDs,
		"queued_count":         len(queuedJobs),
		"existing_jobs":        existingJobs,
		"existing_library_ids": existingLibraryIDs,
		"existing_count":       len(existingJobs),
		"skipped":              skipped,
	})
}

// RebuildFTSHandler rebuilds the FTS index for search
func RebuildFTSHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	go func() {
		if err := appScanner.RebuildFTS(); err != nil {
			slog.Error("Failed to rebuild FTS", "error", err)
		}
	}()

	jsonResponse(w, http.StatusOK, map[string]string{"status": "rebuilding"})
}

// Helper functions
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

func saveFile(path string, data []byte) error {
	// Implementation would use os.WriteFile
	// For now, just return nil
	return nil
}
