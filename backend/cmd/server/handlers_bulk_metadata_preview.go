package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"cryptorum/internal/bulkmeta"
	"cryptorum/internal/db"
	"cryptorum/internal/metaprotection"
)

type bulkMetadataPreviewBook struct {
	ID          int64          `json:"id"`
	Title       string         `json:"title"`
	Before      bulkmeta.State `json:"before"`
	After       bulkmeta.State `json:"after"`
	Changes     []string       `json:"changes"`
	Fingerprint string         `json:"fingerprint"`
}

type bulkMetadataCommon struct {
	Value any  `json:"value"`
	Mixed bool `json:"mixed"`
	Empty int  `json:"empty"`
}

type bulkMetadataPreview struct {
	Books        []bulkMetadataPreviewBook     `json:"books"`
	Common       map[string]bulkMetadataCommon `json:"common"`
	Total        int                           `json:"total"`
	ChangedCount int                           `json:"changed_count"`
}

func previewBulkMetadataHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionManageMetadata) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}
	var req bulkMetadataRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ids, err := resolveBulkMetadataBookIDs(current, req)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to resolve selection")
		return
	}
	if len(ids) == 0 {
		errorResponse(w, http.StatusBadRequest, "No accessible books selected")
		return
	}
	if err := bulkmeta.Validate(req.Operations, req.Sequence, ids, false); err != nil {
		errorResponse(w, http.StatusBadRequest, err.Error())
		return
	}
	preview, err := buildBulkMetadataPreview(ids, userIDForScopedRows(current), req)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load selected metadata")
		return
	}
	jsonResponse(w, http.StatusOK, preview)
}

func buildBulkMetadataPreview(ids []int64, ownerID int64, req bulkMetadataRequest) (bulkMetadataPreview, error) {
	result := bulkMetadataPreview{Books: []bulkMetadataPreviewBook{}, Common: map[string]bulkMetadataCommon{}}
	byID := map[int64]bulkMetadataPreviewBook{}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		args := []any{ownerID}
		placeholders := []string{}
		for _, id := range ids[start:end] {
			args = append(args, id)
			placeholders = append(placeholders, "?")
		}
		rows, err := appDB.Query(fmt.Sprintf(db.BulkMetadataContextSQL, strings.Join(placeholders, ",")), args...)
		if err != nil {
			return result, err
		}
		for rows.Next() {
			var book bulkMetadataPreviewBook
			var authors, tags, genres string
			s := &book.Before
			if err := rows.Scan(&book.ID, &book.Title, &authors, &s.Publisher, &s.Language, &s.Series, &s.SeriesNumber, &s.SeriesNumberDisplay,
				&s.Rating, &tags, &genres, &s.Status, &s.Percent, &s.SpeedPercent); err != nil {
				rows.Close()
				return result, err
			}
			s.Authors = bulkmeta.Clean(parseMetadataJSONList(authors))
			s.Tags = mergeMetadataTagLists(parseMetadataJSONList(tags), parseMetadataJSONList(genres))
			byID[book.ID] = book
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return result, err
		}
	}
	order := ids
	if req.Sequence != nil {
		order = req.Sequence.Order
	}
	for i, id := range order {
		book, exists := byID[id]
		if !exists {
			return result, fmt.Errorf("selected book %d no longer exists", id)
		}
		number := 0.0
		if req.Sequence != nil {
			number = req.Sequence.NumberAt(i)
		}
		book.After, book.Changes = bulkmeta.Apply(book.Before, req.Operations, number)
		book.Fingerprint = bulkmeta.Fingerprint(book.Before, req.Operations)
		if len(book.Changes) > 0 {
			result.ChangedCount++
		}
		result.Books = append(result.Books, book)
	}
	result.Total = len(result.Books)
	for _, field := range bulkmeta.Fields {
		common := bulkMetadataCommon{}
		first := ""
		for i, book := range result.Books {
			value := bulkmeta.Values(book.Before)[field]
			raw, _ := json.Marshal(value)
			if i == 0 {
				common.Value = value
				first = string(raw)
			} else if string(raw) != first {
				common.Mixed = true
			}
			empty := value == nil
			switch v := value.(type) {
			case string:
				empty = strings.TrimSpace(v) == ""
			case []string:
				empty = len(v) == 0
			case float64:
				empty = v == 0
			}
			if empty {
				common.Empty++
			}
		}
		result.Common[field] = common
	}
	return result, nil
}

func stateFromBulkSnapshot(s metaprotection.Snapshot, status string, percent, speedPercent float64) bulkmeta.State {
	return bulkmeta.State{Authors: bulkmeta.Clean(parseMetadataJSONList(s.Authors)), Publisher: s.Publisher, Language: s.Language, Series: s.Series,
		SeriesNumber: s.SeriesNumber, SeriesNumberDisplay: s.SeriesNumberDisplay, Rating: s.Rating,
		Tags: mergeMetadataTagLists(parseMetadataJSONList(s.Tags), parseMetadataJSONList(s.Genres)), Status: status, Percent: percent, SpeedPercent: speedPercent}
}

func applyExplicitBulkMetadataUpdate(bookID, ownerID int64, req bulkMetadataRequest, sequenceNumber float64) (bool, error) {
	tx, err := appDB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	snapshot, exists, err := metaprotection.LoadSnapshot(tx, bookID)
	if err != nil {
		return false, err
	}
	var status string
	var percent, speedPercent float64
	// A missing progress row represents an unstarted book.
	err = tx.QueryRow(db.BulkMetadataProgressSQL, bookID, ownerID).Scan(&status, &percent, &speedPercent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if status == "" {
		status = "unread"
	}
	before := stateFromBulkSnapshot(snapshot, status, percent, speedPercent)
	if expected, ok := req.Expected[bookID]; !ok || expected != bulkmeta.Fingerprint(before, req.Operations) {
		return false, fmt.Errorf("metadata changed since preview; review this book and try again")
	}
	after, changes := bulkmeta.Apply(before, req.Operations, sequenceNumber)
	if len(changes) == 0 {
		return false, nil
	}
	metadataFields := []string{}
	changedFields := map[string]bool{}
	statusChanged := false
	tagsChanged := false
	for _, field := range changes {
		changedFields[field] = true
		if field == "status" {
			statusChanged = true
		} else {
			metadataFields = append(metadataFields, field)
		}
		if field == "tags" {
			tagsChanged = true
		}
	}
	sort.Strings(metadataFields)
	if len(metadataFields) > 0 {
		if exists {
			if err := metaprotection.RecordRevision(tx, snapshot, metadataFields, "bulk_edit", ownerID); err != nil {
				return false, err
			}
		}
		authors, _ := json.Marshal(after.Authors)
		tags := snapshot.Tags
		genres := snapshot.Genres
		if tags == "" {
			tags = "[]"
		}
		if genres == "" {
			genres = "[]"
		}
		if tagsChanged {
			raw, _ := json.Marshal(after.Tags)
			tags = string(raw)
			genres = "[]"
		}
		_, err = tx.Exec(db.BulkMetadataWriteSQL, bookID, string(authors), after.Publisher, after.Language, after.Series, after.SeriesNumber, after.SeriesNumberDisplay,
			after.Rating, tags, genres, metaprotection.MergeLocked(snapshot.LockedFields, metadataFields...), time.Now().Unix(), ownerID,
			changedFields["authors"], changedFields["publisher"], changedFields["language"], changedFields["series"], changedFields["series_number"], changedFields["series_number"], changedFields["rating"], changedFields["tags"], changedFields["tags"])
		if err != nil {
			return false, err
		}
	}
	if statusChanged {
		_, err = tx.Exec(db.BulkMetadataStatusSQL, bookID, after.Status, after.Percent, after.SpeedPercent, time.Now().Unix(), ownerID)
		if err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
