package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type ShelfResponse struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Icon          string `json:"icon"`
	IsMagic       int    `json:"is_magic"`
	RulesJSON     string `json:"rules_json,omitempty"`
	SortBy        string `json:"sort_by,omitempty"`
	SortDir       string `json:"sort_dir,omitempty"`
	SortOrder     int64  `json:"sort_order"`
	BookCount     int64  `json:"book_count"`
	ExcludedCount int64  `json:"excluded_count"`
}

type ShelfExclusionItem struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Authors   string `json:"authors"`
	CoverPath string `json:"cover_path"`
	CreatedAt int64  `json:"created_at"`
}

func parseShelfRulesConditionCount(rulesJSON string) (int, error) {
	if strings.TrimSpace(rulesJSON) == "" {
		return 0, nil
	}
	var rules struct {
		Conditions []struct {
			Field    string      `json:"field"`
			Operator string      `json:"operator"`
			Value    interface{} `json:"value"`
		} `json:"conditions"`
	}
	if err := json.Unmarshal([]byte(rulesJSON), &rules); err != nil {
		return 0, err
	}
	return len(rules.Conditions), nil
}

func shelfRulesActive(rulesJSON string) (bool, error) {
	count, err := parseShelfRulesConditionCount(rulesJSON)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func getShelvesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerClause, ownerArgs := userOwnershipClause(current, "s")
	libraryOwnerClause, libraryOwnerArgs := userOwnershipClause(current, "l")
	queryArgs := append([]interface{}{}, libraryOwnerArgs...)
	queryArgs = append(queryArgs, ownerArgs...)
	rows, err := appDB.Query(`
		SELECT s.id, s.name, COALESCE(s.icon, '') as icon, s.is_magic,
		       COALESCE(s.rules_json, '') as rules_json,
		       COALESCE(s.sort_by, '') as sort_by,
		       COALESCE(s.sort_dir, '') as sort_dir,
		       COALESCE(s.sort_order, 0) as sort_order,
		       COUNT(DISTINCT CASE WHEN bf.id IS NOT NULL AND `+libraryOwnerClause+` AND `+bookCatalogAudioVisibilitySQL+` THEN b.id END) as book_count,
		       (SELECT COUNT(DISTINCT bse.book_id)
		        FROM book_shelf_exclusion bse
		        JOIN book eb ON eb.id = bse.book_id
		        JOIN book_file ebf ON ebf.book_id = eb.id AND ebf.missing_at IS NULL
		        WHERE bse.shelf_id = s.id) as excluded_count
		FROM shelf s
		LEFT JOIN book_shelf bs ON s.id = bs.shelf_id
		LEFT JOIN book b ON bs.book_id = b.id
		LEFT JOIN library l ON b.library_id = l.id
		LEFT JOIN book_file bf ON bf.book_id = b.id AND bf.missing_at IS NULL
		WHERE `+ownerClause+`
		GROUP BY s.id, s.name, s.icon, s.is_magic, s.rules_json, s.sort_by, s.sort_dir, s.sort_order
		ORDER BY CASE WHEN COALESCE(s.sort_order, 0) = 0 THEN 1 ELSE 0 END, s.sort_order, s.name COLLATE NOCASE
	`, queryArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch shelves")
		return
	}

	shelves := []ShelfResponse{}
	for rows.Next() {
		var s ShelfResponse
		if err := rows.Scan(&s.ID, &s.Name, &s.Icon, &s.IsMagic, &s.RulesJSON, &s.SortBy, &s.SortDir, &s.SortOrder, &s.BookCount, &s.ExcludedCount); err != nil {
			continue
		}
		shelves = append(shelves, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch shelves")
		return
	}
	rows.Close()

	for index := range shelves {
		hasRules, parseErr := shelfRulesActive(shelves[index].RulesJSON)
		if parseErr != nil {
			// Legacy malformed rules JSON: degrade gracefully without breaking list
			shelves[index].BookCount = 0
			continue
		}
		if hasRules {
			shelves[index].IsMagic = 1
			count, err := countShelfBooks(shelves[index].ID, shelves[index].RulesJSON, current)
			if err != nil {
				shelves[index].BookCount = 0
				continue
			}
			shelves[index].BookCount = count
		} else if shelves[index].IsMagic == 1 && strings.TrimSpace(shelves[index].RulesJSON) == "" {
			// Legacy magic shelf with empty rules matches all active books
			count, err := countShelfBooks(shelves[index].ID, "", current)
			if err == nil {
				shelves[index].BookCount = count
			}
		}
	}

	jsonResponse(w, http.StatusOK, shelves)
}

func buildMagicShelfConditions(rulesJSON string) (string, []interface{}, error) {
	if strings.TrimSpace(rulesJSON) == "" {
		return "1 = 1", nil, nil
	}

	// Parse rules
	var rules struct {
		Conditions []struct {
			Field    string      `json:"field"`
			Operator string      `json:"operator"`
			Value    interface{} `json:"value"`
		} `json:"conditions"`
	}

	if err := json.Unmarshal([]byte(rulesJSON), &rules); err != nil {
		return "", nil, err
	}

	// Build WHERE clause from conditions
	var conditions []string
	var args []interface{}

	for _, condition := range rules.Conditions {
		switch condition.Field {
		case "status":
			switch condition.Operator {
			case "equals":
				conditions = append(conditions, "COALESCE(rp.status, 'unread') = ?")
				args = append(args, condition.Value)
			case "not_equals":
				conditions = append(conditions, "COALESCE(rp.status, 'unread') != ?")
				args = append(args, condition.Value)
			}
		case "authors":
			switch condition.Operator {
			case "contains":
				key := normalizedAuthorMatchKey(strings.TrimSpace(fmt.Sprintf("%v", condition.Value)))
				if key != "" {
					conditions = append(conditions, `EXISTS (SELECT 1 FROM json_each(COALESCE(bm.authors, '[]')) WHERE `+normalizedAuthorSQLExpression("value")+` LIKE ? ESCAPE '\')`)
					args = append(args, "%"+escapeLikePattern(key)+"%")
				}
			}
		case "series":
			value := strings.TrimSpace(fmt.Sprintf("%v", condition.Value))
			if value == "" {
				break
			}
			switch condition.Operator {
			case "equals":
				conditions = append(conditions, "COALESCE(bm.series, '') = ?")
				args = append(args, value)
			case "contains":
				conditions = append(conditions, `COALESCE(bm.series, '') LIKE ? ESCAPE '\'`)
				args = append(args, "%"+escapeLikePattern(value)+"%")
			}
		case "genres", "tags":
			value := strings.TrimSpace(fmt.Sprintf("%v", condition.Value))
			if value == "" {
				break
			}
			switch condition.Operator {
			case "contains":
				tagCondition := hierarchicalJSONFilterCondition("bm.tags")
				genreCondition := hierarchicalJSONFilterCondition("bm.genres")
				conditions = append(conditions, "("+tagCondition+" OR "+genreCondition+")")
				args = append(args, hierarchicalJSONFilterArgs(value)...)
				args = append(args, hierarchicalJSONFilterArgs(value)...)
			}
		case "publisher":
			value := strings.TrimSpace(fmt.Sprintf("%v", condition.Value))
			if value == "" {
				break
			}
			switch condition.Operator {
			case "equals":
				conditions = append(conditions, "COALESCE(bm.publisher, '') = ?")
				args = append(args, value)
			case "contains":
				conditions = append(conditions, `COALESCE(bm.publisher, '') LIKE ? ESCAPE '\'`)
				args = append(args, "%"+escapeLikePattern(value)+"%")
			}
		case "language":
			value := strings.TrimSpace(fmt.Sprintf("%v", condition.Value))
			if value == "" {
				break
			}
			switch condition.Operator {
			case "equals":
				conditions = append(conditions, "COALESCE(bm.language, '') = ?")
				args = append(args, value)
			}
		case "rating":
			if rating, err := strconv.ParseFloat(fmt.Sprintf("%v", condition.Value), 64); err == nil {
				switch condition.Operator {
				case "equals":
					conditions = append(conditions, "COALESCE(bm.rating, 0) = ?")
					args = append(args, rating)
				case "greater_than":
					conditions = append(conditions, "COALESCE(bm.rating, 0) > ?")
					args = append(args, rating)
				case "less_than":
					conditions = append(conditions, "COALESCE(bm.rating, 0) < ?")
					args = append(args, rating)
				}
			}
		case "page_count":
			if pages, err := strconv.Atoi(fmt.Sprintf("%v", condition.Value)); err == nil {
				switch condition.Operator {
				case "equals":
					conditions = append(conditions, "COALESCE(bm.page_count, 0) = ?")
					args = append(args, pages)
				case "greater_than":
					conditions = append(conditions, "COALESCE(bm.page_count, 0) > ?")
					args = append(args, pages)
				case "less_than":
					conditions = append(conditions, "COALESCE(bm.page_count, 0) < ?")
					args = append(args, pages)
				}
			}
		}
	}

	whereClause := "1 = 1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	} else if len(rules.Conditions) > 0 {
		whereClause = "0 = 1"
	}

	return whereClause, args, nil
}

// buildShelfMembershipSQL returns a WHERE predicate matching all books in a collection:
// manual picks (book_shelf) unioned with any active rule matches minus explicit exclusions.
func buildShelfMembershipSQL(shelfID int64, rulesJSON string) (string, []interface{}, error) {
	hasRules, err := shelfRulesActive(rulesJSON)
	if err != nil {
		return "", nil, err
	}
	if !hasRules {
		return `EXISTS (SELECT 1 FROM book_shelf bs WHERE bs.book_id = b.id AND bs.shelf_id = ?)`, []interface{}{shelfID}, nil
	}

	rulesWhere, rulesArgs, err := buildMagicShelfConditions(rulesJSON)
	if err != nil {
		return "", nil, err
	}
	clause := `(EXISTS (SELECT 1 FROM book_shelf bs WHERE bs.book_id = b.id AND bs.shelf_id = ?) OR ((` + rulesWhere + `) AND NOT EXISTS (SELECT 1 FROM book_shelf_exclusion bse WHERE bse.book_id = b.id AND bse.shelf_id = ?)))`
	args := make([]interface{}, 0, len(rulesArgs)+2)
	args = append(args, shelfID)
	args = append(args, rulesArgs...)
	args = append(args, shelfID)
	return clause, args, nil
}

func evaluateShelfBooks(ctx context.Context, shelfID int64, rulesJSON string, sortBy string, sortDir string, user *AppUser, limit int, offset int) (*sql.Rows, error) {
	membershipClause, membershipArgs, err := buildShelfMembershipSQL(shelfID, rulesJSON)
	if err != nil {
		return nil, err
	}
	ownerClause, ownerArgs := userOwnershipClause(user, "l")
	orderBy := bookListOrderBy(sortBy, sortDir)
	limitSQL := ""
	if limit > 0 {
		limitSQL = " LIMIT ? OFFSET ?"
	}

	query := fmt.Sprintf(`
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
		       COALESCE((SELECT resume_bf.format FROM book_file resume_bf WHERE resume_bf.id = rp.file_id AND resume_bf.missing_at IS NULL), (SELECT bf.format FROM book_file bf WHERE bf.book_id = b.id AND bf.missing_at IS NULL ORDER BY bf.format ASC LIMIT 1), '') as format,
		       COALESCE(rp.file_id, 0) as resume_file_id,
		       `+bookHasAudioSQL+` as has_audio
			FROM book b
			JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			WHERE %s AND %s
			  AND EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)
			  AND %s
			ORDER BY %s%s
		`, membershipClause, ownerClause, bookCatalogAudioVisibilitySQL, orderBy, limitSQL)

	queryArgs := append([]interface{}{userIDForScopedRows(user)}, membershipArgs...)
	queryArgs = append(queryArgs, ownerArgs...)
	if limit > 0 {
		queryArgs = append(queryArgs, limit, offset)
	}
	return appDB.QueryContext(ctx, query, queryArgs...)
}

func countShelfBooks(shelfID int64, rulesJSON string, user *AppUser) (int64, error) {
	membershipClause, membershipArgs, err := buildShelfMembershipSQL(shelfID, rulesJSON)
	if err != nil {
		return 0, err
	}
	ownerClause, ownerArgs := userOwnershipClause(user, "l")

	query := fmt.Sprintf(`
		SELECT COUNT(DISTINCT b.id)
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE %s AND %s
		  AND EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)
		  AND %s
	`, membershipClause, ownerClause, bookCatalogAudioVisibilitySQL)

	queryArgs := append([]interface{}{userIDForScopedRows(user)}, membershipArgs...)
	queryArgs = append(queryArgs, ownerArgs...)
	var count int64
	if err := appDB.QueryRow(query, queryArgs...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func countRuleMatchedBooks(rulesJSON string, excludeShelfID int64, user *AppUser) (int64, error) {
	hasRules, err := shelfRulesActive(rulesJSON)
	if err != nil {
		return 0, err
	}
	if !hasRules {
		return 0, nil
	}
	rulesWhere, rulesArgs, err := buildMagicShelfConditions(rulesJSON)
	if err != nil {
		return 0, err
	}
	ownerClause, ownerArgs := userOwnershipClause(user, "l")

	exclusionClause := ""
	queryArgs := append([]interface{}{userIDForScopedRows(user)}, rulesArgs...)
	if excludeShelfID > 0 {
		exclusionClause = ` AND NOT EXISTS (SELECT 1 FROM book_shelf_exclusion bse WHERE bse.book_id = b.id AND bse.shelf_id = ?)`
		queryArgs = append(queryArgs, excludeShelfID)
	}
	queryArgs = append(queryArgs, ownerArgs...)

	query := fmt.Sprintf(`
		SELECT COUNT(DISTINCT b.id)
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE (%s)%s AND %s
		  AND EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)
		  AND %s
	`, rulesWhere, exclusionClause, ownerClause, bookCatalogAudioVisibilitySQL)

	var count int64
	if err := appDB.QueryRow(query, queryArgs...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func bookMatchesShelfRulesTx(tx *sql.Tx, bookID int64, rulesJSON string, user *AppUser) (bool, error) {
	hasRules, err := shelfRulesActive(rulesJSON)
	if err != nil || !hasRules {
		return false, err
	}
	rulesWhere, rulesArgs, err := buildMagicShelfConditions(rulesJSON)
	if err != nil {
		return false, err
	}
	ownerClause, ownerArgs := userOwnershipClause(user, "l")

	query := fmt.Sprintf(`
		SELECT 1
		FROM book b
		JOIN library l ON b.library_id = l.id
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
		LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
		WHERE b.id = ? AND (%s) AND %s
		LIMIT 1
	`, rulesWhere, ownerClause)

	queryArgs := append([]interface{}{userIDForScopedRows(user), bookID}, rulesArgs...)
	queryArgs = append(queryArgs, ownerArgs...)
	var matched int
	err = tx.QueryRow(query, queryArgs...).Scan(&matched)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func createShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	var req struct {
		Name      string `json:"name"`
		Icon      string `json:"icon"`
		IsMagic   int    `json:"is_magic"`
		RulesJSON string `json:"rules_json"`
		SortBy    string `json:"sort_by"`
		SortDir   string `json:"sort_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		errorResponse(w, http.StatusBadRequest, "Invalid request: name is required")
		return
	}
	hasRules := false
	if strings.TrimSpace(req.RulesJSON) != "" {
		if _, _, err := buildMagicShelfConditions(req.RulesJSON); err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
			return
		}
		var err error
		hasRules, err = shelfRulesActive(req.RulesJSON)
		if err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
			return
		}
	}
	isMagic := 0
	rulesJSON := ""
	if hasRules {
		isMagic = 1
		rulesJSON = req.RulesJSON
	}

	var nextSortOrder int64
	_ = appDB.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) + 1 FROM shelf WHERE owner_user_id = ?`, current.ID).Scan(&nextSortOrder)
	result, err := appDB.Exec(`
		INSERT INTO shelf (name, icon, is_magic, rules_json, sort_by, sort_dir, owner_user_id, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, strings.TrimSpace(req.Name), req.Icon, isMagic, rulesJSON, req.SortBy, req.SortDir, current.ID, nextSortOrder)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to create collection")
		return
	}

	id, _ := result.LastInsertId()
	jsonResponse(w, http.StatusCreated, ShelfResponse{
		ID:        id,
		Name:      strings.TrimSpace(req.Name),
		Icon:      req.Icon,
		IsMagic:   isMagic,
		RulesJSON: rulesJSON,
		SortBy:    req.SortBy,
		SortDir:   req.SortDir,
		SortOrder: nextSortOrder,
	})
}

func getShelfHandler(w http.ResponseWriter, r *http.Request) {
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

	var s ShelfResponse
	libraryOwnerClause, libraryOwnerArgs := userOwnershipClause(current, "l")
	err = appDB.QueryRow(`
		SELECT s.id, s.name, COALESCE(s.icon, '') as icon, s.is_magic,
		       COALESCE(s.rules_json, '') as rules_json,
		       COALESCE(s.sort_by, '') as sort_by,
		       COALESCE(s.sort_dir, '') as sort_dir,
		       COALESCE(s.sort_order, 0) as sort_order,
		       COUNT(DISTINCT CASE WHEN bf.id IS NOT NULL AND `+libraryOwnerClause+` AND `+bookCatalogAudioVisibilitySQL+` THEN b.id END) as book_count,
		       (SELECT COUNT(DISTINCT bse.book_id)
		        FROM book_shelf_exclusion bse
		        JOIN book eb ON eb.id = bse.book_id
		        JOIN book_file ebf ON ebf.book_id = eb.id AND ebf.missing_at IS NULL
		        WHERE bse.shelf_id = s.id) as excluded_count
		FROM shelf s
		LEFT JOIN book_shelf bs ON s.id = bs.shelf_id
		LEFT JOIN book b ON bs.book_id = b.id
		LEFT JOIN library l ON b.library_id = l.id
		LEFT JOIN book_file bf ON bf.book_id = b.id AND bf.missing_at IS NULL
		WHERE s.id = ?
		GROUP BY s.id, s.name, s.icon, s.is_magic, s.rules_json, s.sort_by, s.sort_dir, s.sort_order
	`, append(libraryOwnerArgs, shelfID)...).Scan(&s.ID, &s.Name, &s.Icon, &s.IsMagic, &s.RulesJSON, &s.SortBy, &s.SortDir, &s.SortOrder, &s.BookCount, &s.ExcludedCount)
	if err != nil {
		errorResponse(w, http.StatusNotFound, "Shelf not found")
		return
	}
	hasRules, parseErr := shelfRulesActive(s.RulesJSON)
	if parseErr != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to evaluate collection rules")
		return
	}
	if hasRules {
		s.IsMagic = 1
		count, err := countShelfBooks(s.ID, s.RulesJSON, current)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to count collection books")
			return
		}
		s.BookCount = count
	}

	jsonResponse(w, http.StatusOK, s)
}

func updateShelfOrderHandler(w http.ResponseWriter, r *http.Request) {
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
		ShelfIDs []int64 `json:"shelf_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.ShelfIDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid shelf order")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to start transaction")
		return
	}
	defer tx.Rollback()

	for index, id := range req.ShelfIDs {
		query := `UPDATE shelf SET sort_order = ? WHERE id = ?`
		args := []interface{}{index + 1, id}
		if !userCanAccessAllData(current) {
			query += ` AND owner_user_id = ?`
			args = append(args, current.ID)
		}
		result, err := tx.Exec(query, args...)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to update shelf order")
			return
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save shelf order")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func updateShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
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

	var req struct {
		Name      string `json:"name"`
		Icon      string `json:"icon"`
		RulesJSON string `json:"rules_json"`
		SortBy    string `json:"sort_by"`
		SortDir   string `json:"sort_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		errorResponse(w, http.StatusBadRequest, "Invalid request: name is required")
		return
	}
	hasRules := false
	if strings.TrimSpace(req.RulesJSON) != "" {
		if _, _, err := buildMagicShelfConditions(req.RulesJSON); err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
			return
		}
		hasRules, err = shelfRulesActive(req.RulesJSON)
		if err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
			return
		}
	}
	isMagic := 0
	rulesJSON := ""
	if hasRules {
		isMagic = 1
		rulesJSON = req.RulesJSON
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update collection")
		return
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		UPDATE shelf SET name = ?, icon = ?, is_magic = ?, rules_json = ?, sort_by = ?, sort_dir = ?
		WHERE id = ?
	`, strings.TrimSpace(req.Name), req.Icon, isMagic, rulesJSON, req.SortBy, req.SortDir, shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update collection")
		return
	}
	if !hasRules {
		// No rules left, so clear any stale rule exclusions
		if _, err := tx.Exec(`DELETE FROM book_shelf_exclusion WHERE shelf_id = ?`, shelfID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to clear stale exclusions")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to update collection")
		return
	}

	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status":   "ok",
		"is_magic": isMagic,
	})
}

func deleteShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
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

	_, _ = appDB.Exec("DELETE FROM book_shelf_exclusion WHERE shelf_id = ?", shelfID)
	_, _ = appDB.Exec("DELETE FROM book_shelf WHERE shelf_id = ?", shelfID)
	_, err = appDB.Exec("DELETE FROM shelf WHERE id = ?", shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to delete shelf")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func previewShelfRulesHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	var req struct {
		RulesJSON string `json:"rules_json"`
		ShelfID   int64  `json:"shelf_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.ShelfID > 0 {
		allowed, err := canAccessShelf(current, req.ShelfID)
		if err != nil || !allowed {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}
	}
	count, err := countRuleMatchedBooks(req.RulesJSON, req.ShelfID, current)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]int64{"matching_count": count})
}

func getShelfExclusionsHandler(w http.ResponseWriter, r *http.Request) {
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

	ownerClause, ownerArgs := userOwnershipClause(current, "l")
	queryArgs := append([]interface{}{shelfID}, ownerArgs...)
	rows, err := appDB.Query(`
		SELECT b.id, COALESCE(bm.title, '') as title, COALESCE(bm.authors, '[]') as authors,
		       COALESCE(bm.cover_path, '') as cover_path, bse.created_at
		FROM book_shelf_exclusion bse
		JOIN book b ON b.id = bse.book_id
		JOIN library l ON l.id = b.library_id
		LEFT JOIN book_metadata bm ON bm.book_id = b.id
		WHERE bse.shelf_id = ? AND `+ownerClause+`
		  AND EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)
		ORDER BY bse.created_at DESC, COALESCE(bm.title, '') COLLATE NOCASE ASC
	`, queryArgs...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load excluded items")
		return
	}
	defer rows.Close()

	items := []ShelfExclusionItem{}
	for rows.Next() {
		var item ShelfExclusionItem
		if err := rows.Scan(&item.ID, &item.Title, &item.Authors, &item.CoverPath, &item.CreatedAt); err != nil {
			continue
		}
		items = append(items, item)
	}
	jsonResponse(w, http.StatusOK, items)
}

func removeShelfExclusionHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfID := chi.URLParam(r, "shelfID")
	bookID := chi.URLParam(r, "bookID")
	allowed, err := canAccessShelf(current, mustInt64(shelfID))
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	if _, err := appDB.Exec(`DELETE FROM book_shelf_exclusion WHERE shelf_id = ? AND book_id = ?`, shelfID, bookID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to restore excluded item")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func clearShelfExclusionsHandler(w http.ResponseWriter, r *http.Request) {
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

	if _, err := appDB.Exec(`DELETE FROM book_shelf_exclusion WHERE shelf_id = ?`, shelfID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to clear excluded items")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func convertShelfRulesToManualHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	shelfIDStr := chi.URLParam(r, "shelfID")
	shelfID := mustInt64(shelfIDStr)
	allowed, err := canAccessShelf(current, shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var rulesJSON string
	if err := appDB.QueryRow(`SELECT COALESCE(rules_json, '') FROM shelf WHERE id = ?`, shelfID).Scan(&rulesJSON); err != nil {
		errorResponse(w, http.StatusNotFound, "Collection not found")
		return
	}

	// Optional override: if the request body includes unsaved rules_json, snapshot those instead
	var req struct {
		RulesJSON *string `json:"rules_json"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.RulesJSON != nil {
			rulesJSON = *req.RulesJSON
		}
	}

	hasRules, err := shelfRulesActive(rulesJSON)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
		return
	}

	var matchedIDs []int64
	if hasRules {
		rulesWhere, rulesArgs, err := buildMagicShelfConditions(rulesJSON)
		if err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid collection rules JSON")
			return
		}
		ownerClause, ownerArgs := userOwnershipClause(current, "l")
		query := fmt.Sprintf(`
			SELECT DISTINCT b.id
			FROM book b
			JOIN library l ON b.library_id = l.id
			LEFT JOIN book_metadata bm ON b.id = bm.book_id
			LEFT JOIN reading_progress rp ON b.id = rp.book_id AND rp.owner_user_id = ?
			WHERE (%s)
			  AND NOT EXISTS (SELECT 1 FROM book_shelf_exclusion bse WHERE bse.book_id = b.id AND bse.shelf_id = ?)
			  AND %s
			  AND EXISTS (SELECT 1 FROM book_file active_bf WHERE active_bf.book_id = b.id AND active_bf.missing_at IS NULL)
			  AND %s
		`, rulesWhere, ownerClause, bookCatalogAudioVisibilitySQL)
		queryArgs := append([]interface{}{userIDForScopedRows(current)}, rulesArgs...)
		queryArgs = append(queryArgs, shelfID)
		queryArgs = append(queryArgs, ownerArgs...)
		rows, err := appDB.Query(query, queryArgs...)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to evaluate collection rules")
			return
		}
		for rows.Next() {
			var bookID int64
			if err := rows.Scan(&bookID); err == nil {
				matchedIDs = append(matchedIDs, bookID)
			}
		}
		rows.Close()
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to convert collection")
		return
	}
	defer tx.Rollback()

	for _, bookID := range matchedIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO book_shelf (book_id, shelf_id) VALUES (?, ?)`, bookID, shelfID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to snapshot matching items")
			return
		}
	}
	if _, err := tx.Exec(`UPDATE shelf SET rules_json = '', is_magic = 0 WHERE id = ?`, shelfID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to clear collection rules")
		return
	}
	if _, err := tx.Exec(`DELETE FROM book_shelf_exclusion WHERE shelf_id = ?`, shelfID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to clear collection exclusions")
		return
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to convert collection")
		return
	}

	count, _ := countShelfBooks(shelfID, "", current)
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status":     "ok",
		"book_count": count,
	})
}

func getShelfBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfIDStr := chi.URLParam(r, "shelfID")
	shelfID := mustInt64(shelfIDStr)
	allowed, err := canAccessShelf(current, shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	limit := 0
	offset := 0
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, parseErr := strconv.Atoi(rawLimit); parseErr == nil && parsed > 0 {
			if parsed > 500 {
				parsed = 500
			}
			limit = parsed
		}
	}
	if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset")); rawOffset != "" {
		if parsed, parseErr := strconv.Atoi(rawOffset); parseErr == nil && parsed >= 0 {
			offset = parsed
		}
	}

	var rulesJSON string
	var sortBy string
	var sortDir string
	err = appDB.QueryRow("SELECT COALESCE(rules_json, ''), COALESCE(sort_by, ''), COALESCE(sort_dir, '') FROM shelf WHERE id = ?", shelfID).Scan(&rulesJSON, &sortBy, &sortDir)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch shelf info")
		return
	}

	rows, err := evaluateShelfBooks(r.Context(), shelfID, rulesJSON, sortBy, sortDir, current, limit, offset)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to fetch shelf books")
		return
	}
	defer rows.Close()

	type BookResponse struct {
		ID                  int64   `json:"id"`
		LibraryID           int64   `json:"library_id"`
		AddedAt             int64   `json:"added_at"`
		Title               string  `json:"title"`
		Authors             string  `json:"authors"`
		Series              string  `json:"series"`
		SeriesNumber        float64 `json:"series_number"`
		SeriesNumberDisplay string  `json:"series_number_display"`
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

	jsonResponse(w, http.StatusOK, books)
}

func addBookToShelfHandler(w http.ResponseWriter, r *http.Request) {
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

	var req struct {
		BookID int64 `json:"book_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BookID == 0 {
		errorResponse(w, http.StatusBadRequest, "Invalid request: book_id is required")
		return
	}

	bookAllowed, err := canAccessBook(current, req.BookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !bookAllowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to add book to collection")
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM book_shelf_exclusion WHERE book_id = ? AND shelf_id = ?`, req.BookID, shelfID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to add book to collection")
		return
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO book_shelf (book_id, shelf_id) VALUES (?, ?)`, req.BookID, shelfID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to add book to collection")
		return
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to add book to collection")
		return
	}

	jsonResponse(w, http.StatusCreated, map[string]string{"status": "ok"})
}

func removeBookFromShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfIDStr := chi.URLParam(r, "shelfID")
	bookIDStr := chi.URLParam(r, "bookID")
	shelfID := mustInt64(shelfIDStr)
	bookID := mustInt64(bookIDStr)

	allowed, err := canAccessShelf(current, shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	bookAllowed, err := canAccessBook(current, bookID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
		return
	}
	if !bookAllowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var rulesJSON string
	_ = appDB.QueryRow(`SELECT COALESCE(rules_json, '') FROM shelf WHERE id = ?`, shelfID).Scan(&rulesJSON)

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to remove book from collection")
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM book_shelf WHERE shelf_id = ? AND book_id = ?", shelfID, bookID); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to remove book from collection")
		return
	}
	matched, err := bookMatchesShelfRulesTx(tx, bookID, rulesJSON, current)
	if err == nil && matched {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO book_shelf_exclusion (book_id, shelf_id, created_at) VALUES (?, ?, ?)`, bookID, shelfID, time.Now().Unix()); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to exclude book from collection rules")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to remove book from collection")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func bulkRemoveBooksFromShelfHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	shelfIDStr := chi.URLParam(r, "shelfID")
	shelfID := mustInt64(shelfIDStr)

	var req struct {
		BookIDs []int64 `json:"book_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.BookIDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "No books selected")
		return
	}

	allowed, err := canAccessShelf(current, shelfID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to verify shelf access")
		return
	}
	if !allowed {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	var rulesJSON string
	_ = appDB.QueryRow(`SELECT COALESCE(rules_json, '') FROM shelf WHERE id = ?`, shelfID).Scan(&rulesJSON)

	tx, err := appDB.Begin()
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to remove books from collection")
		return
	}
	defer tx.Rollback()

	now := time.Now().Unix()
	for _, bookID := range req.BookIDs {
		bookAllowed, err := canAccessBook(current, bookID)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to verify book access")
			return
		}
		if !bookAllowed {
			errorResponse(w, http.StatusForbidden, "Permission denied")
			return
		}

		if _, err := tx.Exec("DELETE FROM book_shelf WHERE shelf_id = ? AND book_id = ?", shelfID, bookID); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to remove books from collection")
			return
		}
		matched, matchErr := bookMatchesShelfRulesTx(tx, bookID, rulesJSON, current)
		if matchErr == nil && matched {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO book_shelf_exclusion (book_id, shelf_id, created_at) VALUES (?, ?, ?)`, bookID, shelfID, now); err != nil {
				errorResponse(w, http.StatusInternalServerError, "Failed to exclude book from collection rules")
				return
			}
		}
	}

	if err := tx.Commit(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to remove books from collection")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
