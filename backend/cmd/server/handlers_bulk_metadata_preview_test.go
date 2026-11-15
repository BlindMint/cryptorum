package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cryptorum/internal/bulkmeta"
)

func bulkRaw(value any) json.RawMessage { encoded, _ := json.Marshal(value); return encoded }
func setupExplicitBulkTest(t *testing.T) {
	setupDashboardHandlerTestDB(t)
	mustExec(t, `UPDATE book SET library_id=1 WHERE id=2`)
	mustExec(t, `UPDATE book_metadata SET authors='["Old Author","Co Author"]',publisher='Existing',series='Original',series_number=7,series_number_display='VII',genres='["Legacy Genre"]',tags='["Keep"]' WHERE book_id=1`)
	mustExec(t, `UPDATE book_metadata SET authors='["Other Author"]',publisher='',series='Original',series_number=8 WHERE book_id=2`)
	mustExec(t, `INSERT INTO reading_progress (book_id,owner_user_id,status,percent,updated_at) VALUES (2,1,'unread',0,0)`)
	mustExec(t, `UPDATE reading_progress SET percent=37,speed_reader_percent=12 WHERE book_id=1 AND owner_user_id=1`)
}
func explicitRequest(t *testing.T, ops map[string]bulkmeta.Operation, sequence *bulkmeta.Sequence) (bulkMetadataRequest, bulkMetadataPreview) {
	t.Helper()
	req := bulkMetadataRequest{BookIDs: []int64{1, 2}, Operations: ops, Sequence: sequence, Expected: map[int64]string{}}
	preview, err := buildBulkMetadataPreview(req.BookIDs, 1, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, book := range preview.Books {
		req.Expected[book.ID] = book.Fingerprint
	}
	if err := validateBulkMetadataRequest(req); err != nil {
		t.Fatal(err)
	}
	return req, preview
}
func TestExplicitBulkAuthorsPreviewAndApply(t *testing.T) {
	setupExplicitBulkTest(t)
	req, preview := explicitRequest(t, map[string]bulkmeta.Operation{"authors": {Mode: "add", Values: []string{"New Author", "old author"}}}, nil)
	if preview.ChangedCount != 2 || !preview.Common["authors"].Mixed {
		t.Fatalf("preview=%+v", preview)
	}
	for _, book := range preview.Books {
		changed, err := applyExplicitBulkMetadataUpdate(book.ID, 1, req, 0)
		if err != nil || !changed {
			t.Fatalf("apply: %v %v", changed, err)
		}
		got, err := buildBulkMetadataPreview([]int64{book.ID}, 1, bulkMetadataRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if string(bulkRaw(got.Books[0].Before)) != string(bulkRaw(book.After)) {
			t.Fatalf("preview differs from saved values: %+v / %+v", book.After, got.Books[0].Before)
		}
	}
	var authors, locked string
	_ = appDB.QueryRow(`SELECT authors,locked_fields FROM book_metadata WHERE book_id=1`).Scan(&authors, &locked)
	if !strings.Contains(authors, "Co Author") || !strings.Contains(authors, "New Author") || !strings.Contains(locked, `"authors"`) {
		t.Fatalf("authors=%s locked=%s", authors, locked)
	}
	req, _ = explicitRequest(t, map[string]bulkmeta.Operation{"authors": {Mode: "replace", Values: []string{"Doe, Jane"}}}, nil)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatal(err)
	}
	_ = appDB.QueryRow(`SELECT authors FROM book_metadata WHERE book_id=1`).Scan(&authors)
	if authors != `["Doe, Jane"]` {
		t.Fatalf("replacement or comma lost: %s", authors)
	}
}
func TestExplicitBulkFillMissingAndNoOpDoNotProtectUnchangedFields(t *testing.T) {
	setupExplicitBulkTest(t)
	req, preview := explicitRequest(t, map[string]bulkmeta.Operation{"publisher": {Mode: "fill-missing", Value: bulkRaw("New Publisher")}}, nil)
	if preview.ChangedCount != 1 || preview.Common["publisher"].Empty != 1 {
		t.Fatalf("preview=%+v", preview)
	}
	for _, id := range req.BookIDs {
		if _, err := applyExplicitBulkMetadataUpdate(id, 1, req, 0); err != nil {
			t.Fatal(err)
		}
	}
	var publisher, locked string
	var revisions int
	_ = appDB.QueryRow(`SELECT publisher,COALESCE(locked_fields,'[]') FROM book_metadata WHERE book_id=1`).Scan(&publisher, &locked)
	_ = appDB.QueryRow(`SELECT COUNT(*) FROM book_metadata_revision WHERE book_id=1`).Scan(&revisions)
	if publisher != "Existing" || strings.Contains(locked, `"publisher"`) || revisions != 0 {
		t.Fatalf("unchanged publisher touched: %s %s %d", publisher, locked, revisions)
	}
	_ = appDB.QueryRow(`SELECT publisher FROM book_metadata WHERE book_id=2`).Scan(&publisher)
	if publisher != "New Publisher" {
		t.Fatal(publisher)
	}
}
func TestExplicitBulkDetectsConflictsButAllowsUnrelatedEdits(t *testing.T) {
	setupExplicitBulkTest(t)
	req, _ := explicitRequest(t, map[string]bulkmeta.Operation{"authors": {Mode: "replace", Values: []string{"Replacement"}}}, nil)
	mustExec(t, `UPDATE book_metadata SET publisher='Unrelated correction' WHERE book_id=1`)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatalf("unrelated correction blocked: %v", err)
	}
	mustExec(t, `UPDATE book_metadata SET authors='["Edited elsewhere"]' WHERE book_id=2`)
	if _, err := applyExplicitBulkMetadataUpdate(2, 1, req, 0); err == nil || !strings.Contains(err.Error(), "changed since preview") {
		t.Fatalf("missing conflict: %v", err)
	}
	var authors string
	_ = appDB.QueryRow(`SELECT authors FROM book_metadata WHERE book_id=2`).Scan(&authors)
	if authors != `["Edited elsewhere"]` {
		t.Fatal("overwrote a newer edit")
	}
}
func TestExplicitBulkSeriesPreservesNumbersAndClearsTagsIncludingLegacyGenres(t *testing.T) {
	setupExplicitBulkTest(t)
	req, _ := explicitRequest(t, map[string]bulkmeta.Operation{"series": {Mode: "set", Value: bulkRaw("New Series")}, "tags": {Mode: "clear"}}, nil)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatal(err)
	}
	var number float64
	var display, tags, genres string
	_ = appDB.QueryRow(`SELECT series_number,series_number_display,tags,genres FROM book_metadata WHERE book_id=1`).Scan(&number, &display, &tags, &genres)
	if number != 7 || display != "VII" || tags != "[]" || genres != "[]" {
		t.Fatalf("series/tags: %v %s %s %s", number, display, tags, genres)
	}
}
func TestExplicitBulkStatusReconcilesProgressAndUnreadResetsPositions(t *testing.T) {
	setupExplicitBulkTest(t)
	mustExec(t, `INSERT INTO reading_position (book_id,file_id,owner_user_id,channel,percent,active_reader_mode) VALUES (1,1,1,'standard',37,'epub_paginated')`)
	req, _ := explicitRequest(t, map[string]bulkmeta.Operation{"status": {Mode: "set", Value: bulkRaw("finished")}}, nil)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatal(err)
	}
	var percent float64
	var timestamp int64
	var positions int
	_ = appDB.QueryRow(`SELECT percent,updated_at FROM reading_progress WHERE book_id=1 AND owner_user_id=1`).Scan(&percent, &timestamp)
	_ = appDB.QueryRow(`SELECT COUNT(*) FROM reading_position WHERE book_id=1`).Scan(&positions)
	if percent != 100 || timestamp <= 100 || positions != 1 {
		t.Fatalf("completion: %v %v %v", percent, timestamp, positions)
	}
	req, _ = explicitRequest(t, map[string]bulkmeta.Operation{"status": {Mode: "set", Value: bulkRaw("unread")}}, nil)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatal(err)
	}
	_ = appDB.QueryRow(`SELECT COUNT(*) FROM reading_position WHERE book_id=1`).Scan(&positions)
	_ = appDB.QueryRow(`SELECT percent FROM reading_progress WHERE book_id=1 AND owner_user_id=1`).Scan(&percent)
	if positions != 0 || percent != 0 {
		t.Fatalf("unread did not reset position: %d %v", positions, percent)
	}
}
func TestExplicitBulkSequenceJobAndPerBookFailures(t *testing.T) {
	setupExplicitBulkTest(t)
	req, preview := explicitRequest(t, map[string]bulkmeta.Operation{"series_number": {Mode: "sequence"}}, &bulkmeta.Sequence{Start: 2, Increment: .5, Order: []int64{2, 1}})
	if preview.Books[0].ID != 2 || preview.Books[0].After.SeriesNumber != 2 || preview.Books[1].After.SeriesNumber != 2.5 {
		t.Fatalf("sequence preview: %+v", preview)
	}
	req.BookIDs = append([]int64{}, req.Sequence.Order...)
	// A concurrent correction should fail only that book, preserving the fixed numbering order.
	mustExec(t, `UPDATE book_metadata SET series_number=90 WHERE book_id=1`)
	mustExec(t, `INSERT INTO metadata_job (id,job_type,title,status,total_items,created_at) VALUES (100,'bulk_metadata_update','Test','queued',2,1)`)
	processBulkMetadataUpdateJob(100, req, 1, "Test")
	var second, first float64
	var completed, failed int
	var result string
	_ = appDB.QueryRow(`SELECT series_number FROM book_metadata WHERE book_id=2`).Scan(&second)
	_ = appDB.QueryRow(`SELECT series_number FROM book_metadata WHERE book_id=1`).Scan(&first)
	_ = appDB.QueryRow(`SELECT completed_items,failed_items,result_json FROM metadata_job WHERE id=100`).Scan(&completed, &failed, &result)
	if second != 2 || first != 90 || completed != 1 || failed != 1 || !strings.Contains(result, "changed since preview") {
		t.Fatalf("job results: %v %v %v %v %s", second, first, completed, failed, result)
	}
}
func TestBulkPreviewEndpointAndValidation(t *testing.T) {
	setupExplicitBulkTest(t)
	request := httptest.NewRequest(http.MethodPost, "/api/books/bulk-metadata/preview", strings.NewReader(`{"filter":{"library_id":"1"},"operations":{"publisher":{"mode":"fill-missing","value":"New"}}}`))
	request = request.WithContext(authContextWithUser(request.Context(), &AppUser{ID: 1, IsAdmin: true}))
	rec := httptest.NewRecorder()
	previewBulkMetadataHandler(rec, request)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview %d: %s", rec.Code, rec.Body.String())
	}
	var preview bulkMetadataPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Total != 2 || preview.ChangedCount != 1 {
		t.Fatalf("wrong full-selection counts: %+v", preview)
	}
	for _, body := range []string{`{"book_ids":[1],"operations":{}}`, `{"book_ids":[1],"operations":{"authors":{"mode":"replace","values":["A"]}}}`, `{"book_ids":[1],"operations":{"publisher":{"mode":"add","value":"X"}}}`} {
		request := httptest.NewRequest(http.MethodPost, "/api/books/bulk-metadata", strings.NewReader(body))
		request = request.WithContext(authContextWithUser(request.Context(), &AppUser{ID: 1, IsAdmin: true}))
		rec := httptest.NewRecorder()
		bulkUpdateMetadataHandler(rec, request)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid update accepted %d: %s", rec.Code, rec.Body.String())
		}
	}
}

func TestBulkContextIncludesEntireLargeSelection(t *testing.T) {
	setupExplicitBulkTest(t)
	tx, err := appDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, 405)
	for id := int64(10); id < 415; id++ {
		if _, err := tx.Exec(`INSERT INTO book (id,library_id,added_at,last_scanned) VALUES (?,1,1,1)`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO book_metadata (book_id,title,authors,publisher,tags,genres) VALUES (?,'Extra','[]','','[]','[]')`, id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	req := bulkMetadataRequest{Operations: map[string]bulkmeta.Operation{"publisher": {Mode: "fill-missing", Value: bulkRaw("Publisher")}}}
	preview, err := buildBulkMetadataPreview(ids, 1, req)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Total != 405 || preview.ChangedCount != 405 || preview.Common["publisher"].Empty != 405 || len(preview.Books) != 405 {
		t.Fatalf("large selection truncated: %d %d %d %d", preview.Total, preview.ChangedCount, preview.Common["publisher"].Empty, len(preview.Books))
	}
}

func TestExplicitBulkPreservesUntouchedRawFields(t *testing.T) {
	setupExplicitBulkTest(t)
	original := `[" Author With Spaces ", "Author With Spaces"]`
	mustExec(t, `UPDATE book_metadata SET authors=? WHERE book_id=1`, original)
	req, _ := explicitRequest(t, map[string]bulkmeta.Operation{"publisher": {Mode: "set", Value: bulkRaw("Changed")}}, nil)
	if _, err := applyExplicitBulkMetadataUpdate(1, 1, req, 0); err != nil {
		t.Fatal(err)
	}
	var actual string
	_ = appDB.QueryRow(`SELECT authors FROM book_metadata WHERE book_id=1`).Scan(&actual)
	if actual != original {
		t.Fatalf("Keep unchanged rewrote unrelated authors: %s", actual)
	}
}

func TestCombinedTagPreviewMatchesSavedMetadata(t *testing.T) {
	setupExplicitBulkTest(t)
	req, preview := explicitRequest(t, map[string]bulkmeta.Operation{"tags": {Mode: "modify", Values: []string{"New"}, Remove: []string{"Legacy Genre"}}}, nil)
	if preview.ChangedCount != 2 {
		t.Fatalf("preview=%+v", preview)
	}
	for _, book := range preview.Books {
		if changed, err := applyExplicitBulkMetadataUpdate(book.ID, 1, req, 0); err != nil || !changed {
			t.Fatalf("apply %v %v", changed, err)
		}
		got, err := buildBulkMetadataPreview([]int64{book.ID}, 1, bulkMetadataRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if string(bulkRaw(got.Books[0].Before)) != string(bulkRaw(book.After)) {
			t.Fatalf("saved metadata differs from preview: %+v", got.Books[0].Before)
		}
	}
	var tags, genres, locked string
	_ = appDB.QueryRow(`SELECT tags, genres, locked_fields FROM book_metadata WHERE book_id=1`).Scan(&tags, &genres, &locked)
	if tags != `["Keep","New"]` || genres != "[]" || !strings.Contains(locked, `"tags"`) {
		t.Fatalf("tags=%s genres=%s locks=%s", tags, genres, locked)
	}
}
