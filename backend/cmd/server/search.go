package main

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	searchMaxResults        = 1000
	searchDefaultPageLimit  = 50
	searchCandidateLimit    = 1000
	searchFallbackScanLimit = 5000
	searchRelatedLimit      = 100
	minBookSearchScore      = 1.45
)

type parsedBookIDQuery struct {
	ID       int64
	Explicit bool
	OK       bool
}

func parseBookIDQuery(raw string) parsedBookIDQuery {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return parsedBookIDQuery{}
	}

	explicit := false
	numPart := trimmed
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(trimmed, "#"):
		explicit = true
		numPart = strings.TrimSpace(trimmed[1:])
	case strings.HasPrefix(lower, "id:"):
		explicit = true
		numPart = strings.TrimSpace(trimmed[3:])
	case strings.HasPrefix(lower, "book:"):
		explicit = true
		numPart = strings.TrimSpace(trimmed[5:])
	}

	if numPart == "" {
		return parsedBookIDQuery{}
	}
	for i := 0; i < len(numPart); i++ {
		if numPart[i] < '0' || numPart[i] > '9' {
			return parsedBookIDQuery{}
		}
	}
	id, err := strconv.ParseInt(numPart, 10, 64)
	if err != nil || id <= 0 {
		return parsedBookIDQuery{}
	}
	return parsedBookIDQuery{
		ID:       id,
		Explicit: explicit,
		OK:       true,
	}
}

func appendBookListSearchCondition(searchQuery string, conditions *[]string, args *[]interface{}) {
	idQuery := parseBookIDQuery(searchQuery)
	if idQuery.OK && idQuery.Explicit {
		*conditions = append(*conditions, "b.id = ?")
		*args = append(*args, idQuery.ID)
		return
	}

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
	tokens := filterQueryTokens(searchQuery)
	if len(tokens) == 0 {
		if idQuery.OK {
			*conditions = append(*conditions, "b.id = ?")
			*args = append(*args, idQuery.ID)
		}
		return
	}

	if idQuery.OK {
		tokenExprs := make([]string, 0, len(tokens))
		tokenArgs := make([]interface{}, 0, len(tokens))
		for _, token := range tokens {
			tokenExprs = append(tokenExprs, searchText+` LIKE ? ESCAPE '\'`)
			tokenArgs = append(tokenArgs, "%"+escapeLikePattern(token)+"%")
		}
		*conditions = append(*conditions, "(b.id = ? OR ("+strings.Join(tokenExprs, " AND ")+"))")
		*args = append(*args, idQuery.ID)
		*args = append(*args, tokenArgs...)
		return
	}

	for _, token := range tokens {
		*conditions = append(*conditions, searchText+` LIKE ? ESCAPE '\'`)
		*args = append(*args, "%"+escapeLikePattern(token)+"%")
	}
}

type SearchResult struct {
	ID                  int64   `json:"id"`
	Title               string  `json:"title"`
	Authors             string  `json:"authors"`
	Description         string  `json:"description"`
	Series              string  `json:"series,omitempty"`
	SeriesNumber        float64 `json:"series_number,omitempty"`
	SeriesNumberDisplay string  `json:"series_number_display,omitempty"`
	Format              string  `json:"format,omitempty"`
	FilePath            string  `json:"file_path,omitempty"`
	CoverPath           string  `json:"cover_path"`
	Status              string  `json:"status"`
	Percent             float64 `json:"percent"`
	Opened              bool    `json:"opened"`
	AddedAt             int64   `json:"added_at"`
	LastReadAt          int64   `json:"last_read_at"`
	ResumeFileID        int64   `json:"resume_file_id,omitempty"`
	HasAudio            bool    `json:"has_audio"`
}

type SearchResultsPage struct {
	Results []SearchResult `json:"results"`
	Total   int            `json:"total"`
	Offset  int            `json:"offset"`
	Limit   int            `json:"limit"`
	HasMore bool           `json:"has_more"`
}

type bookSearchCandidate struct {
	result   SearchResult
	ftsRank  float64
	hasFTS   bool
	position int
}

type scoredBookSearchResult struct {
	result SearchResult
	score  float64
}

type BookSearchFilters struct {
	Author          []string
	Series          []string
	Genre           []string
	Tags            []string
	Status          []string
	Format          []string
	Publisher       []string
	Language        []string
	FilterMode      string
	ValueFilterMode string
	Sort            string
	SortDir         string
}

const activeFileSearchTextSQL = `COALESCE((
	SELECT group_concat(
		COALESCE(bf.format, '') || ' ' ||
		CASE
			WHEN lp.path IS NOT NULL AND bf.path = lp.path THEN ''
			WHEN lp.path IS NOT NULL AND bf.path LIKE lp.path || '/%' THEN substr(bf.path, length(lp.path) + 2)
			ELSE bf.path
		END,
		' '
	)
	FROM book_file bf
	LEFT JOIN library_path lp
		ON lp.library_id = b.library_id
		AND (bf.path = lp.path OR bf.path LIKE lp.path || '/%')
	WHERE bf.book_id = b.id AND bf.missing_at IS NULL
), '')`

func searchBooks(query string, libraryID string, current *AppUser, filters BookSearchFilters, offset int, limit int) (SearchResultsPage, error) {
	offset, limit = normalizeSearchPagination(offset, limit)
	idQuery := parseBookIDQuery(query)
	queryTokens := searchTokens(query)
	if len(queryTokens) == 0 {
		queryTokens = rawSearchTokens(query)
	}
	if len(queryTokens) == 0 && !idQuery.OK {
		return SearchResultsPage{
			Results: []SearchResult{},
			Offset:  offset,
			Limit:   limit,
		}, nil
	}

	var exactIDCandidate *bookSearchCandidate
	if idQuery.OK {
		var err error
		exactIDCandidate, err = queryBookCandidateByID(idQuery.ID, libraryID, current, filters)
		if err != nil {
			return SearchResultsPage{}, err
		}
	}

	// Explicit ID lookups (#10936, id:10936, book:10936) return the exact book first
	// followed by closely related titles (same series, then same author).
	if idQuery.OK && idQuery.Explicit {
		scored := make([]scoredBookSearchResult, 0, 16)
		if exactIDCandidate != nil {
			scored = append(scored, scoredBookSearchResult{
				result: exactIDCandidate.result,
				score:  100.0,
			})
			scored = appendRelatedBookIDResults(scored, exactIDCandidate.result, libraryID, current, filters, 50.0, 25.0)
		}
		return finalizeBookSearchPage(scored, filters.Sort, filters.SortDir, offset, limit), nil
	}

	candidates := make(map[int64]bookSearchCandidate)
	if len(queryTokens) > 0 {
		if ftsQuery := buildFTSQuery(queryTokens); ftsQuery != "" {
			ftsCandidates, err := queryFTSBookCandidates(ftsQuery, libraryID, current, filters)
			if err == nil {
				for i, candidate := range ftsCandidates {
					candidate.hasFTS = true
					candidate.position = i
					candidates[candidate.result.ID] = candidate
				}
			}
		}

		tokenCandidates, err := queryTokenLikeBookCandidates(queryTokens, libraryID, current, filters)
		if err != nil {
			return SearchResultsPage{}, err
		}
		for _, candidate := range tokenCandidates {
			if existing, exists := candidates[candidate.result.ID]; exists {
				candidate.hasFTS = existing.hasFTS
				candidate.position = existing.position
				candidate.ftsRank = existing.ftsRank
			}
			candidates[candidate.result.ID] = candidate
		}

		// For multi-token queries where one token has a typo (e.g. "teh founding"),
		// pull FTS OR candidates on the remaining tokens before falling back to a full scan.
		if len(queryTokens) > 1 && len(candidates) < searchCandidateLimit {
			if ftsOrQuery := buildFTSOrQuery(queryTokens); ftsOrQuery != "" {
				if orCandidates, orErr := queryFTSBookCandidates(ftsOrQuery, libraryID, current, filters); orErr == nil {
					for _, candidate := range orCandidates {
						if _, exists := candidates[candidate.result.ID]; !exists {
							candidates[candidate.result.ID] = candidate
						}
					}
				}
			}
		}

		if len(candidates) < searchCandidateLimit {
			fallbackCandidates, err := queryFallbackBookCandidates(libraryID, current, filters)
			if err != nil {
				return SearchResultsPage{}, err
			}
			for _, candidate := range fallbackCandidates {
				if _, exists := candidates[candidate.result.ID]; !exists {
					candidates[candidate.result.ID] = candidate
				}
			}
		}
	}

	scored := make([]scoredBookSearchResult, 0, len(candidates)+1)
	nonIDTextMatches := 0
	exactIncluded := false
	for _, candidate := range candidates {
		score := scoreBookSearchCandidateWithQuery(query, queryTokens, candidate)
		if exactIDCandidate != nil && candidate.result.ID == exactIDCandidate.result.ID {
			if score < 45.0 {
				score = 45.0
			}
			exactIncluded = true
		} else if score >= minBookSearchScore {
			nonIDTextMatches++
		}
		if score >= minBookSearchScore {
			scored = append(scored, scoredBookSearchResult{
				result: candidate.result,
				score:  score,
			})
		}
	}

	if exactIDCandidate != nil && !exactIncluded {
		scored = append(scored, scoredBookSearchResult{
			result: exactIDCandidate.result,
			score:  45.0,
		})
	}

	// For bare numeric queries (e.g. "10936"), only expand to same-series / same-author
	// titles when there are no normal text matches, avoiding noise on years or numeric titles
	// like "1984", "2001", or "2024".
	if exactIDCandidate != nil && nonIDTextMatches == 0 {
		scored = appendRelatedBookIDResults(scored, exactIDCandidate.result, libraryID, current, filters, 30.0, 15.0)
	}

	return finalizeBookSearchPage(scored, filters.Sort, filters.SortDir, offset, limit), nil
}

func finalizeBookSearchPage(scored []scoredBookSearchResult, sortBy, sortDir string, offset, limit int) SearchResultsPage {
	sortScoredBookSearchResults(scored, sortBy, sortDir)

	if len(scored) > searchMaxResults {
		scored = scored[:searchMaxResults]
	}

	total := len(scored)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}

	page := scored[offset:end]
	results := make([]SearchResult, len(page))
	for i, item := range page {
		results[i] = item.result
	}
	return SearchResultsPage{
		Results: results,
		Total:   total,
		Offset:  offset,
		Limit:   limit,
		HasMore: end < total,
	}
}

func queryBookCandidateByID(bookID int64, libraryID string, current *AppUser, filters BookSearchFilters) (*bookSearchCandidate, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	var libraryClause string
	var libraryArgs []interface{}
	if libraryID != "" {
		libraryClause = " AND b.library_id = ?"
		libraryArgs = append(libraryArgs, libraryID)
	}
	filterClause, filterArgs := buildBookSearchFilterClause(filters)

	args := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	args = append(args, libraryArgs...)
	args = append(args, filterArgs...)
	args = append(args, bookID)

	var candidate bookSearchCandidate
	err := appDB.QueryRow(`
		SELECT b.id,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       `+activeFileSearchTextSQL+` as file_path,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       b.added_at,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio
		FROM book b
		LEFT JOIN book_metadata bm ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (`+ownerClause+`) AND `+bookCatalogAudioVisibilitySQL+libraryClause+filterClause+` AND b.id = ?
		LIMIT 1
	`, args...).Scan(
		&candidate.result.ID,
		&candidate.result.Title,
		&candidate.result.Authors,
		&candidate.result.Description,
		&candidate.result.Series,
		&candidate.result.SeriesNumber,
		&candidate.result.SeriesNumberDisplay,
		&candidate.result.Format,
		&candidate.result.FilePath,
		&candidate.result.CoverPath,
		&candidate.result.Status,
		&candidate.result.Percent,
		&candidate.result.Opened,
		&candidate.result.AddedAt,
		&candidate.result.LastReadAt,
		&candidate.result.ResumeFileID,
		&candidate.result.HasAudio,
	)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return nil, nil
		}
		return nil, err
	}
	return &candidate, nil
}

func appendRelatedBookIDResults(
	scored []scoredBookSearchResult,
	anchor SearchResult,
	libraryID string,
	current *AppUser,
	filters BookSearchFilters,
	seriesBaseScore float64,
	authorBaseScore float64,
) []scoredBookSearchResult {
	seen := make(map[int64]bool, len(scored)+1)
	seen[anchor.ID] = true
	for _, item := range scored {
		seen[item.result.ID] = true
	}

	remaining := searchRelatedLimit

	// Tier 2: same series (ordered by series number, then title).
	if series := strings.TrimSpace(anchor.Series); series != "" && remaining > 0 {
		seriesMatches, err := queryRelatedBooksByCondition(
			"LOWER(TRIM(COALESCE(bm.series, ''))) = LOWER(TRIM(?))",
			[]interface{}{series},
			anchor.ID,
			libraryID,
			current,
			filters,
			remaining,
		)
		if err == nil && len(seriesMatches) > 0 {
			sort.Slice(seriesMatches, func(i, j int) bool {
				return compareSeriesSearchResults(seriesMatches[i], seriesMatches[j], false) < 0
			})
			for idx, match := range seriesMatches {
				if seen[match.ID] || remaining <= 0 {
					continue
				}
				seen[match.ID] = true
				scored = append(scored, scoredBookSearchResult{
					result: match,
					score:  seriesBaseScore - float64(idx)*0.001,
				})
				remaining--
			}
		}
	}

	// Tier 3: same author(s) (skip publisher/genre to avoid noisy dumps).
	if remaining > 0 {
		authors := parseSearchAuthorsList(anchor.Authors)
		if len(authors) > 0 {
			var clauses []string
			var condArgs []interface{}
			addCond := func(sqlExpr string, args ...interface{}) {
				clauses = append(clauses, "("+sqlExpr+")")
				condArgs = append(condArgs, args...)
			}
			for _, author := range authors {
				addAuthorFilterCondition(addCond, "bm.authors", author)
			}
			if len(clauses) > 0 {
				authorMatches, err := queryRelatedBooksByCondition(
					"("+strings.Join(clauses, " OR ")+")",
					condArgs,
					anchor.ID,
					libraryID,
					current,
					filters,
					remaining,
				)
				if err == nil && len(authorMatches) > 0 {
					sort.Slice(authorMatches, func(i, j int) bool {
						return compareSeriesSearchResults(authorMatches[i], authorMatches[j], false) < 0
					})
					for idx, match := range authorMatches {
						if seen[match.ID] || remaining <= 0 {
							continue
						}
						seen[match.ID] = true
						scored = append(scored, scoredBookSearchResult{
							result: match,
							score:  authorBaseScore - float64(idx)*0.001,
						})
						remaining--
					}
				}
			}
		}
	}

	return scored
}

func parseSearchAuthorsList(raw string) []string {
	var parsed []string
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		out := make([]string, 0, len(parsed))
		for _, a := range parsed {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	}
	if trimmed := strings.TrimSpace(raw); trimmed != "" && trimmed != "[]" {
		return []string{trimmed}
	}
	return nil
}

func queryRelatedBooksByCondition(
	extraCondition string,
	extraArgs []interface{},
	excludeBookID int64,
	libraryID string,
	current *AppUser,
	filters BookSearchFilters,
	limit int,
) ([]SearchResult, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	var libraryClause string
	var libraryArgs []interface{}
	if libraryID != "" {
		libraryClause = " AND b.library_id = ?"
		libraryArgs = append(libraryArgs, libraryID)
	}
	filterClause, filterArgs := buildBookSearchFilterClause(filters)

	args := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	args = append(args, libraryArgs...)
	args = append(args, filterArgs...)
	args = append(args, excludeBookID)
	args = append(args, extraArgs...)
	args = append(args, limit)

	rows, err := appDB.Query(`
		SELECT b.id,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       `+activeFileSearchTextSQL+` as file_path,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       b.added_at,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (`+ownerClause+`) AND `+bookCatalogAudioVisibilitySQL+libraryClause+filterClause+` AND b.id != ? AND `+extraCondition+`
		ORDER BY COALESCE(bm.series_number, 0) ASC, LOWER(COALESCE(bm.title, '')) ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var result SearchResult
		if err := rows.Scan(
			&result.ID,
			&result.Title,
			&result.Authors,
			&result.Description,
			&result.Series,
			&result.SeriesNumber,
			&result.SeriesNumberDisplay,
			&result.Format,
			&result.FilePath,
			&result.CoverPath,
			&result.Status,
			&result.Percent,
			&result.Opened,
			&result.AddedAt,
			&result.LastReadAt,
			&result.ResumeFileID,
			&result.HasAudio,
		); err != nil {
			continue
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func normalizeSearchPagination(offset int, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > searchMaxResults {
		offset = searchMaxResults
	}
	if limit <= 0 || limit > searchDefaultPageLimit {
		limit = searchDefaultPageLimit
	}
	return offset, limit
}

func queryFTSBookCandidates(ftsQuery string, libraryID string, current *AppUser, filters BookSearchFilters) ([]bookSearchCandidate, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	var libraryClause string
	var libraryArgs []interface{}
	if libraryID != "" {
		libraryClause = " AND b.library_id = ?"
		libraryArgs = append(libraryArgs, libraryID)
	}
	filterClause, filterArgs := buildBookSearchFilterClause(filters)

	args := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	args = append(args, libraryArgs...)
	args = append(args, filterArgs...)
	args = append(args, ftsQuery, searchCandidateLimit)
	rows, err := appDB.Query(`
		SELECT b.id,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       `+activeFileSearchTextSQL+` as file_path,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       b.added_at,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio,
		       bm25(book_fts, 5.0, 3.0, 0.5, 2.0) as rank
		FROM book_fts
		JOIN book_metadata bm ON bm.id = book_fts.rowid
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (`+ownerClause+`) AND `+bookCatalogAudioVisibilitySQL+libraryClause+filterClause+` AND book_fts MATCH ?
		ORDER BY rank
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []bookSearchCandidate
	for rows.Next() {
		var candidate bookSearchCandidate
		if err := rows.Scan(
			&candidate.result.ID,
			&candidate.result.Title,
			&candidate.result.Authors,
			&candidate.result.Description,
			&candidate.result.Series,
			&candidate.result.SeriesNumber,
			&candidate.result.SeriesNumberDisplay,
			&candidate.result.Format,
			&candidate.result.FilePath,
			&candidate.result.CoverPath,
			&candidate.result.Status,
			&candidate.result.Percent,
			&candidate.result.Opened,
			&candidate.result.AddedAt,
			&candidate.result.LastReadAt,
			&candidate.result.ResumeFileID,
			&candidate.result.HasAudio,
			&candidate.ftsRank,
		); err != nil {
			continue
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func queryTokenLikeBookCandidates(
	queryTokens []string,
	libraryID string,
	current *AppUser,
	filters BookSearchFilters,
) ([]bookSearchCandidate, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	var libraryClause string
	var libraryArgs []interface{}
	if libraryID != "" {
		libraryClause = " AND b.library_id = ?"
		libraryArgs = append(libraryArgs, libraryID)
	}
	filterClause, filterArgs := buildBookSearchFilterClause(filters)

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
	tokenConditions := make([]string, 0, len(queryTokens))
	args := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	args = append(args, libraryArgs...)
	args = append(args, filterArgs...)
	for _, token := range queryTokens {
		tokenConditions = append(tokenConditions, searchText+" LIKE ?")
		args = append(args, "%"+token+"%")
	}
	args = append(args, searchCandidateLimit)

	rows, err := appDB.Query(`
		SELECT b.id,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       `+activeFileSearchTextSQL+` as file_path,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       b.added_at,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (`+ownerClause+`) AND `+bookCatalogAudioVisibilitySQL+libraryClause+filterClause+` AND `+strings.Join(tokenConditions, " AND ")+`
		ORDER BY
			CASE WHEN LOWER(COALESCE(bm.title, '')) LIKE ? THEN 0 ELSE 1 END,
			b.added_at DESC
		LIMIT ?
	`, append(args[:len(args)-1], "%"+strings.Join(queryTokens, "%")+"%", args[len(args)-1])...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []bookSearchCandidate
	for rows.Next() {
		var candidate bookSearchCandidate
		if err := rows.Scan(
			&candidate.result.ID,
			&candidate.result.Title,
			&candidate.result.Authors,
			&candidate.result.Description,
			&candidate.result.Series,
			&candidate.result.SeriesNumber,
			&candidate.result.SeriesNumberDisplay,
			&candidate.result.Format,
			&candidate.result.FilePath,
			&candidate.result.CoverPath,
			&candidate.result.Status,
			&candidate.result.Percent,
			&candidate.result.Opened,
			&candidate.result.AddedAt,
			&candidate.result.LastReadAt,
			&candidate.result.ResumeFileID,
			&candidate.result.HasAudio,
		); err != nil {
			continue
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func queryFallbackBookCandidates(libraryID string, current *AppUser, filters BookSearchFilters) ([]bookSearchCandidate, error) {
	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	var libraryClause string
	var libraryArgs []interface{}
	if libraryID != "" {
		libraryClause = " AND b.library_id = ?"
		libraryArgs = append(libraryArgs, libraryID)
	}
	filterClause, filterArgs := buildBookSearchFilterClause(filters)

	args := append([]interface{}{userIDForScopedRows(current)}, ownerArgs...)
	args = append(args, libraryArgs...)
	args = append(args, filterArgs...)
	args = append(args, searchFallbackScanLimit)
	rows, err := appDB.Query(`
		SELECT b.id,
		       COALESCE(bm.title, '') as title,
		       COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.description, '') as description,
		       COALESCE(bm.series, '') as series,
		       COALESCE(bm.series_number, 0) as series_number,
		       COALESCE(bm.series_number_display, '') as series_number_display,
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       `+activeFileSearchTextSQL+` as file_path,
		       COALESCE(bm.cover_path, '') as cover_path,
		       COALESCE(rp.status, 'unread') as status,
		       COALESCE(rp.percent, 0) as percent,
		       CASE WHEN rp.book_id IS NOT NULL THEN 1 ELSE 0 END as opened,
		       b.added_at,
		       COALESCE(rp.updated_at, 0) as last_read_at,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio
		FROM book_metadata bm
		JOIN book b ON bm.book_id = b.id
		JOIN library l ON b.library_id = l.id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (`+ownerClause+`) AND `+bookCatalogAudioVisibilitySQL+libraryClause+filterClause+`
		ORDER BY b.added_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []bookSearchCandidate
	for rows.Next() {
		var candidate bookSearchCandidate
		if err := rows.Scan(
			&candidate.result.ID,
			&candidate.result.Title,
			&candidate.result.Authors,
			&candidate.result.Description,
			&candidate.result.Series,
			&candidate.result.SeriesNumber,
			&candidate.result.SeriesNumberDisplay,
			&candidate.result.Format,
			&candidate.result.FilePath,
			&candidate.result.CoverPath,
			&candidate.result.Status,
			&candidate.result.Percent,
			&candidate.result.Opened,
			&candidate.result.AddedAt,
			&candidate.result.LastReadAt,
			&candidate.result.ResumeFileID,
			&candidate.result.HasAudio,
		); err != nil {
			continue
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func buildBookSearchFilterClause(filters BookSearchFilters) (string, []interface{}) {
	var filterGroups []sqlFilterGroup

	addFilterGroup := func(build func(add func(string, ...interface{}))) {
		if group, ok := buildFilterGroup(filters.ValueFilterMode, build); ok {
			filterGroups = append(filterGroups, group)
		}
	}

	if group, ok := buildORFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Status {
			add("COALESCE(rp.status, 'unread') = ?", value)
		}
	}); ok {
		filterGroups = append(filterGroups, group)
	}
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Author {
			addAuthorFilterCondition(add, "bm.authors", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Series {
			add("COALESCE(bm.series, '') = ?", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Genre {
			addTagOrGenreFilterCondition(add, value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Tags {
			addTagOrGenreFilterCondition(add, value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Format {
			format := strings.ToLower(strings.TrimSpace(value))
			if format != "" {
				add("EXISTS (SELECT 1 FROM book_file filter_bf WHERE filter_bf.book_id = b.id AND filter_bf.missing_at IS NULL AND LOWER(filter_bf.format) = ?)", format)
			}
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Publisher {
			add("COALESCE(bm.publisher, '') = ?", value)
		}
	})
	addFilterGroup(func(add func(string, ...interface{})) {
		for _, value := range filters.Language {
			add("COALESCE(bm.language, '') = ?", value)
		}
	})

	condition, args := combineFilterGroups(filterGroups, filters.FilterMode)
	if condition == "" {
		return "", nil
	}
	return " AND " + condition, args
}

func sortScoredBookSearchResults(scored []scoredBookSearchResult, sortBy, sortDir string) {
	desc := strings.EqualFold(sortDir, "desc")
	sortBy = strings.TrimSpace(sortBy)
	if sortBy == "" {
		sortBy = "relevance"
	}

	sort.Slice(scored, func(i, j int) bool {
		left := scored[i].result
		right := scored[j].result
		compare := 0
		switch sortBy {
		case "authors":
			compare = strings.Compare(normalizedSortKey(authorsSearchText(left.Authors)), normalizedSortKey(authorsSearchText(right.Authors)))
		case "added_at":
			compare = compareInt64(left.AddedAt, right.AddedAt)
		case "last_read":
			compare = compareInt64(left.LastReadAt, right.LastReadAt)
		case "series":
			compare = compareSeriesSearchResults(left, right, desc)
			return compare < 0
		case "relevance":
			if math.Abs(scored[i].score-scored[j].score) < 0.0001 {
				return strings.Compare(normalizedSortKey(left.Title), normalizedSortKey(right.Title)) < 0
			}
			if strings.EqualFold(sortDir, "asc") {
				return scored[i].score < scored[j].score
			}
			return scored[i].score > scored[j].score
		default:
			compare = strings.Compare(normalizedSortKey(left.Title), normalizedSortKey(right.Title))
		}
		if compare == 0 {
			compare = strings.Compare(normalizedSortKey(left.Title), normalizedSortKey(right.Title))
		}
		if desc {
			return compare > 0
		}
		return compare < 0
	})
}

func compareInt64(left, right int64) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func compareSeriesNumber(left, right float64) int {
	if left == 0 && right != 0 {
		return 1
	}
	if left != 0 && right == 0 {
		return -1
	}
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func compareMissingLast(left, right string) int {
	left = normalizedSortKey(left)
	right = normalizedSortKey(right)
	if left == "" && right != "" {
		return 1
	}
	if left != "" && right == "" {
		return -1
	}
	return strings.Compare(left, right)
}

func compareSeriesSearchResults(left, right SearchResult, desc bool) int {
	leftSeries := normalizedSortKey(left.Series)
	rightSeries := normalizedSortKey(right.Series)
	if leftSeries == "" && rightSeries != "" {
		return 1
	}
	if leftSeries != "" && rightSeries == "" {
		return -1
	}

	seriesCompare := strings.Compare(leftSeries, rightSeries)
	if desc {
		seriesCompare = -seriesCompare
	}
	if seriesCompare != 0 {
		return seriesCompare
	}

	numberCompare := compareSeriesNumber(left.SeriesNumber, right.SeriesNumber)
	if desc && left.SeriesNumber != 0 && right.SeriesNumber != 0 {
		numberCompare = -numberCompare
	}
	if numberCompare != 0 {
		return numberCompare
	}

	return strings.Compare(normalizedSortKey(left.Title), normalizedSortKey(right.Title))
}

func buildFTSQuery(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if len([]rune(token)) < 2 {
			continue
		}
		parts = append(parts, token+"*")
	}
	return strings.Join(parts, " AND ")
}

func buildFTSOrQuery(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if len([]rune(token)) < 2 {
			continue
		}
		parts = append(parts, token+"*")
	}
	return strings.Join(parts, " OR ")
}

func scoreBookSearchCandidate(queryTokens []string, candidate bookSearchCandidate) float64 {
	return scoreBookSearchCandidateWithQuery(strings.Join(queryTokens, " "), queryTokens, candidate)
}

func scoreBookSearchCandidateWithQuery(rawQuery string, queryTokens []string, candidate bookSearchCandidate) float64 {
	seriesText := seriesSearchText(candidate.result)
	authorText := authorsSearchText(candidate.result.Authors)
	fileText := candidate.result.Format + " " + candidate.result.FilePath

	titleScore, titleCoverage := scoreSearchField(queryTokens, candidate.result.Title)
	authorsScore, authorsCoverage := scoreSearchField(queryTokens, authorText)
	seriesScore, seriesCoverage := scoreSearchField(queryTokens, seriesText)
	descriptionScore, descriptionCoverage := scoreSearchField(queryTokens, candidate.result.Description)
	fileScore, fileCoverage := scoreSearchField(queryTokens, fileText)

	totalCoverage := combinedSearchCoverage(queryTokens, []string{
		candidate.result.Title,
		authorText,
		seriesText,
		candidate.result.Description,
		fileText,
	})
	if totalCoverage < requiredSearchCoverage(len(queryTokens)) {
		return 0
	}

	bestCoverage := math.Max(titleCoverage, math.Max(authorsCoverage, math.Max(seriesCoverage, math.Max(descriptionCoverage, fileCoverage))))

	score := titleScore*6.0 + authorsScore*4.5 + seriesScore*2.5 + fileScore*1.0 + descriptionScore*0.4
	score += totalCoverage * 2.5
	if bestCoverage >= 1 {
		score += 1.5
	}
	if candidate.hasFTS {
		score += 0.5 + math.Max(0, 0.5*(1.0-(float64(candidate.position)/float64(searchCandidateLimit))))
	}

	// Tiered exact & close-match hierarchy:
	// 1. Exact / fuzzy full title match
	// 2. Exact / fuzzy full author match
	// 3. Title prefix / phrase / precision match
	// 4. Series exact / phrase match
	// 5. Combined multi-field / description / filepath matches
	normRawQuery := normalizeSearchText(rawQuery)
	normTokenPhrase := strings.Join(queryTokens, " ")
	normTitle := normalizeSearchText(candidate.result.Title)
	rawQueryTokens := rawSearchTokens(rawQuery)
	rawTitleTokens := rawSearchTokens(candidate.result.Title)
	contentTitleTokens := searchTokens(candidate.result.Title)

	if normTitle != "" && normRawQuery != "" {
		normTitleNoArt := stripLeadingSearchArticle(normTitle)
		normQueryNoArt := stripLeadingSearchArticle(normRawQuery)
		switch {
		case normTitle == normRawQuery:
			score += 18.0
		case normTitleNoArt != "" && normQueryNoArt != "" && normTitleNoArt == normQueryNoArt:
			score += 15.0
		case titleCoverage >= 1 && len(rawTitleTokens) > 0 && len(rawTitleTokens) == len(queryTokens) && len(queryTokens) == len(rawQueryTokens) && titleScore >= 0.78:
			// Fuzzy full-title match where every raw query token matches every raw title token
			// (e.g. "teh founding" vs "The Founding").
			score += 12.0
		case hasWordPrefix(normTitle, normRawQuery):
			score += 9.0
		case normQueryNoArt != "" && hasWordPrefix(normTitleNoArt, normQueryNoArt):
			score += 6.5
		case exactNormalizedContains(normTitle, normRawQuery) || (normTokenPhrase != "" && exactNormalizedContains(normTitle, normTokenPhrase)):
			score += 4.5
		}
	}

	// Reward tighter title precision (e.g. "The Founding" beats "The Founding of the First Empire").
	if titleCoverage > 0 {
		denom := len(contentTitleTokens)
		matchedTokens := int(math.Round(titleCoverage * float64(len(queryTokens))))
		if matchedTokens > denom {
			denom = len(rawTitleTokens)
		}
		if denom > 0 {
			precision := math.Min(1.0, float64(matchedTokens)/float64(denom))
			score += precision * titleScore * 4.0
		}
	}

	// Exact / close author match boost (e.g. searching "Dan Abnett" or "Abnett, Dan").
	score += scoreAuthorExactnessBonus(rawQuery, normRawQuery, queryTokens, candidate.result.Authors)

	// Series exact / phrase boost.
	if normSeries := normalizeSearchText(candidate.result.Series); normSeries != "" && normRawQuery != "" {
		if normSeries == normRawQuery {
			score += 7.0
		} else if hasWordPrefix(normSeries, normRawQuery) {
			score += 4.0
		} else if exactNormalizedContains(normSeries, normRawQuery) || (normTokenPhrase != "" && exactNormalizedContains(normSeries, normTokenPhrase)) {
			score += 2.5
		}
	}

	return score
}

func stripLeadingSearchArticle(normalized string) string {
	for _, prefix := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(normalized, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(normalized, prefix))
		}
	}
	return normalized
}

func hasWordPrefix(haystack, prefix string) bool {
	if haystack == "" || prefix == "" {
		return false
	}
	if haystack == prefix {
		return true
	}
	return strings.HasPrefix(haystack, prefix+" ")
}

func scoreAuthorExactnessBonus(rawQuery, normRawQuery string, queryTokens []string, rawAuthors string) float64 {
	if normRawQuery == "" || len(queryTokens) == 0 {
		return 0
	}
	var authors []string
	if err := json.Unmarshal([]byte(rawAuthors), &authors); err != nil {
		trimmed := strings.TrimSpace(rawAuthors)
		if trimmed != "" && trimmed != "[]" {
			authors = []string{trimmed}
		}
	}
	queryKey := normalizedAuthorMatchKey(rawQuery)
	best := 0.0
	for _, author := range authors {
		normAuthor := normalizeSearchText(author)
		if normAuthor == "" {
			continue
		}
		authorKey := normalizedAuthorMatchKey(author)
		switch {
		case normAuthor == normRawQuery || (queryKey != "" && authorKey == queryKey):
			return 14.0
		default:
			authorTokens := rawSearchTokens(author)
			fieldScore, fieldCov := scoreSearchField(queryTokens, author)
			if fieldCov >= 1 && len(authorTokens) == len(queryTokens) && fieldScore >= 0.80 {
				if 10.0 > best {
					best = 10.0
				}
			} else if len(queryTokens) >= 1 && (hasWordPrefix(normAuthor, normRawQuery) || exactNormalizedContains(normAuthor, normRawQuery)) {
				if 5.0 > best {
					best = 5.0
				}
			}
		}
	}
	return best
}

func seriesSearchText(result SearchResult) string {
	var parts []string
	if result.Series != "" {
		parts = append(parts, result.Series)
	}
	if result.SeriesNumberDisplay != "" {
		parts = append(parts, result.SeriesNumberDisplay)
	}
	if result.SeriesNumber != 0 {
		parts = append(parts, strconvFormatSeriesNumber(result.SeriesNumber))
	}
	return strings.Join(parts, " ")
}

func strconvFormatSeriesNumber(value float64) string {
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func scoreSearchField(queryTokens []string, field string) (float64, float64) {
	// Keep stop words on the candidate side so misspelled stop words in queries
	// (e.g. "teh founding" vs "The Founding") can still fuzzy-match the candidate.
	fieldTokens := rawSearchTokens(field)
	if len(queryTokens) == 0 || len(fieldTokens) == 0 {
		return 0, 0
	}

	total := 0.0
	matched := 0
	for _, queryToken := range queryTokens {
		best := 0.0
		for _, fieldToken := range fieldTokens {
			if score := scoreSearchToken(queryToken, fieldToken); score > best {
				best = score
			}
		}
		if best >= 0.62 {
			matched++
			total += best
		}
	}
	return total / float64(len(queryTokens)), float64(matched) / float64(len(queryTokens))
}

func combinedSearchCoverage(queryTokens []string, fields []string) float64 {
	if len(queryTokens) == 0 {
		return 0
	}
	allFieldTokens := make([]string, 0, len(fields)*4)
	for _, field := range fields {
		allFieldTokens = append(allFieldTokens, rawSearchTokens(field)...)
	}
	if len(allFieldTokens) == 0 {
		return 0
	}
	matched := 0
	for _, queryToken := range queryTokens {
		best := 0.0
		for _, fieldToken := range allFieldTokens {
			if score := scoreSearchToken(queryToken, fieldToken); score > best {
				best = score
			}
		}
		if best >= 0.62 {
			matched++
		}
	}
	return float64(matched) / float64(len(queryTokens))
}

func requiredSearchCoverage(tokenCount int) float64 {
	if tokenCount <= 2 {
		return 1
	}
	if tokenCount == 3 {
		return 0.67
	}
	return 0.6
}

func scoreSearchToken(queryToken string, candidateToken string) float64 {
	if queryToken == "" || candidateToken == "" {
		return 0
	}
	if queryToken == candidateToken {
		return 1
	}
	if singularSearchToken(queryToken) == singularSearchToken(candidateToken) {
		return 0.96
	}
	qRunes := []rune(queryToken)
	cRunes := []rune(candidateToken)
	qLen := len(qRunes)
	cLen := len(cRunes)

	// Forward prefix (user typing a prefix of a candidate word) scores high.
	if strings.HasPrefix(candidateToken, queryToken) {
		return 0.9
	}
	// Reverse prefix is only allowed for substantial roots (>= 4 chars and at least half query length)
	// so short words like "he", "in", or "the" never match "hero", "inside", or "theory".
	if cLen >= 4 && cLen*2 >= qLen && strings.HasPrefix(queryToken, candidateToken) {
		return 0.8
	}
	if qLen >= 4 && strings.Contains(candidateToken, queryToken) {
		return 0.78
	}
	if cLen >= 4 && cLen*2 >= qLen && strings.Contains(queryToken, candidateToken) {
		return 0.74
	}

	minLen := min(qLen, cLen)
	if minLen <= 2 {
		// Only allow exact 2-char adjacent transposition (e.g. "ot" <-> "to"),
		// preventing 2-letter stop words ("at", "in") from matching 3-letter words ("cat", "sin").
		if qLen == 2 && cLen == 2 && qRunes[0] == cRunes[1] && qRunes[1] == cRunes[0] {
			return 0.7
		}
		return 0
	}

	distance := damerauLevenshteinDistance(queryToken, candidateToken)
	maxLen := max(qLen, cLen)
	switch {
	case maxLen <= 4 && distance == 1:
		return 0.7
	case maxLen <= 7 && distance <= 1:
		return 0.82
	case maxLen > 7 && distance <= 2:
		return 0.74
	default:
		return 0
	}
}

func rawSearchTokens(value string) []string {
	normalized := normalizeSearchText(value)
	if normalized == "" {
		return nil
	}

	rawTokens := strings.Fields(normalized)
	tokens := make([]string, 0, len(rawTokens))
	seen := make(map[string]bool, len(rawTokens))
	for _, token := range rawTokens {
		if len([]rune(token)) < 2 {
			continue
		}
		if !seen[token] {
			tokens = append(tokens, token)
			seen[token] = true
		}
	}
	return tokens
}

func searchTokens(value string) []string {
	normalized := normalizeSearchText(value)
	if normalized == "" {
		return nil
	}

	rawTokens := strings.Fields(normalized)
	tokens := make([]string, 0, len(rawTokens))
	seen := make(map[string]bool)
	for _, token := range rawTokens {
		if len([]rune(token)) < 2 || searchStopWords[token] {
			continue
		}
		if !seen[token] {
			tokens = append(tokens, token)
			seen[token] = true
		}
	}
	return tokens
}

// filterQueryTokens returns search tokens for SQL LIKE filtering and never
// returns an empty slice for a non-blank query, preventing stop-word or
// single-character queries (e.g. "the", "a", "1") from dropping the filter.
func filterQueryTokens(value string) []string {
	if tokens := searchTokens(value); len(tokens) > 0 {
		return tokens
	}

	normalized := normalizeSearchText(value)
	if normalized != "" {
		rawTokens := strings.Fields(normalized)
		tokens := make([]string, 0, len(rawTokens))
		seen := make(map[string]bool, len(rawTokens))
		for _, token := range rawTokens {
			if token == "" || seen[token] {
				continue
			}
			tokens = append(tokens, token)
			seen[token] = true
		}
		if len(tokens) > 0 {
			return tokens
		}
	}

	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return nil
	}
	return []string{trimmed}
}

func escapeLikePattern(value string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(value)
}

func normalizeSearchText(value string) string {
	var builder strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(stripDiacritics(value)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastSpace = false
		default:
			if !lastSpace {
				builder.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(builder.String())
}

func singularSearchToken(token string) string {
	if len(token) <= 3 {
		return token
	}
	if strings.HasSuffix(token, "ies") && len(token) > 4 {
		return strings.TrimSuffix(token, "ies") + "y"
	}
	if strings.HasSuffix(token, "es") && len(token) > 4 {
		return strings.TrimSuffix(token, "es")
	}
	if strings.HasSuffix(token, "s") && !strings.HasSuffix(token, "ss") {
		return strings.TrimSuffix(token, "s")
	}
	return token
}

func exactNormalizedContains(field string, query string) bool {
	return strings.Contains(normalizeSearchText(field), normalizeSearchText(query))
}

func authorsSearchText(raw string) string {
	var authors []string
	if err := json.Unmarshal([]byte(raw), &authors); err == nil {
		parts := make([]string, 0, len(authors)*2)
		for _, author := range authors {
			parts = append(parts, author, normalizedAuthorMatchKey(author))
		}
		return strings.Join(parts, " ")
	}
	return raw + " " + normalizedAuthorMatchKey(raw)
}

func damerauLevenshteinDistance(left string, right string) int {
	a := []rune(left)
	b := []rune(right)
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}

	dist := make([][]int, len(a)+1)
	for i := range dist {
		dist[i] = make([]int, len(b)+1)
		dist[i][0] = i
	}
	for j := 1; j <= len(b); j++ {
		dist[0][j] = j
	}

	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			dist[i][j] = min(
				dist[i-1][j]+1,
				dist[i][j-1]+1,
				dist[i-1][j-1]+cost,
			)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				dist[i][j] = min(dist[i][j], dist[i-2][j-2]+1)
			}
		}
	}
	return dist[len(a)][len(b)]
}

var searchStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"by": true, "for": true, "from": true, "in": true, "into": true, "is": true,
	"of": true, "on": true, "or": true, "the": true, "to": true, "with": true,
}
