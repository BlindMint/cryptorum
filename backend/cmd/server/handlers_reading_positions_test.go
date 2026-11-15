package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cryptorum/internal/db"

	"github.com/go-chi/chi/v5"
)

func setupReadingPositionHandlerTestDB(t *testing.T) {
	t.Helper()
	previousDB := appDB
	testDB, err := db.New(t.TempDir())
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	appDB = testDB
	t.Cleanup(func() {
		_ = testDB.Close()
		appDB = previousDB
	})

	mustExec(t, `INSERT INTO library (id, name, owner_user_id) VALUES (1, 'Main', 1)`)
	mustExec(t, `
		INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id)
		VALUES (1, 1, 100, 100, 1)
	`)
	mustExec(t, `
		INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id)
		VALUES (10, 1, 'test.pdf', 'pdf', 1000, 'hash-one', 100, 1),
		       (11, 1, 'test.epub', 'epub', 1000, 'hash-two', 100, 1)
	`)
}

func readingPositionRequest(method, path, body string, params map[string]string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{ID: 1, IsAdmin: true}))
	routeCtx := chi.NewRouteContext()
	for key, value := range params {
		routeCtx.URLParams.Add(key, value)
	}
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func startPositionSession(t *testing.T, fileID int64, channel, mode string) (int64, readingPosition) {
	t.Helper()
	recorder := httptest.NewRecorder()
	body := fmt.Sprintf(`{"file_id":%d,"channel":%q,"reader_mode":%q}`, fileID, channel, mode)
	req := readingPositionRequest(http.MethodPost, "/api/books/1/reading-sessions", body, map[string]string{"bookID": "1"})
	StartReadingPositionSessionHandler(recorder, req)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("start session status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Session struct {
			ID int64 `json:"id"`
		} `json:"session"`
		Position readingPosition `json:"position"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode start response: %v", err)
	}
	return response.Session.ID, response.Position
}

func savePosition(t *testing.T, sessionID, sequence, revision int64, percent float64, reachedEnd bool) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	body := fmt.Sprintf(`{
		"client_sequence":%d,
		"base_revision":%d,
		"reader_mode":"pdf",
		"percent":%f,
		"locator":{"type":"pdf_page","page":228,"total_pages":736},
		"source_hash":"hash-one",
		"reached_end":%t
	}`, sequence, revision, percent, reachedEnd)
	req := readingPositionRequest(
		http.MethodPut,
		fmt.Sprintf("/api/books/1/reading-sessions/%d/position", sessionID),
		body,
		map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)},
	)
	SaveReadingPositionHandler(recorder, req)
	return recorder
}

func updateSessionActivity(t *testing.T, sessionID, activeSeconds int64) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	body := fmt.Sprintf(`{"active_seconds":%d}`, activeSeconds)
	req := readingPositionRequest(
		http.MethodPut,
		fmt.Sprintf("/api/books/1/reading-sessions/%d/activity", sessionID),
		body,
		map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)},
	)
	UpdateReadingSessionActivityHandler(recorder, req)
	return recorder
}

func TestReadingPositionSessionMigratesLegacyProgressToExplicitFile(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	mustExec(t, `
		INSERT INTO reading_progress (book_id, percent, page, status, updated_at, owner_user_id)
		VALUES (1, 31, 228, 'reading', 100, 1)
	`)

	_, position := startPositionSession(t, 10, "standard", "pdf")
	if position.FileID != 10 || position.Percent != 31 || position.Revision != 1 {
		t.Fatalf("unexpected migrated position: %+v", position)
	}
	locator := position.Locators["pdf"]
	if locator.Revision != position.Revision || !strings.Contains(string(locator.Locator), `"page":228`) {
		t.Fatalf("legacy page locator was not adopted: %+v", locator)
	}
}

func TestStartingAlternateFileDoesNotResetBookSummaryProgress(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	mustExec(t, `
		INSERT INTO reading_progress (
			book_id, file_id, percent, speed_file_id, speed_reader_percent,
			status, updated_at, legacy_standard_adopted, legacy_speed_adopted, owner_user_id
		) VALUES (1, 10, 48, 10, 22, 'reading', 100, 1, 1, 1)
	`)

	_, standardPosition := startPositionSession(t, 11, "standard", "epub_paginated")
	if standardPosition.Percent != 0 {
		t.Fatalf("new alternate-file position = %v, want 0", standardPosition.Percent)
	}
	_, speedPosition := startPositionSession(t, 11, "speed", "speed")
	if speedPosition.Percent != 0 {
		t.Fatalf("new alternate-file speed position = %v, want 0", speedPosition.Percent)
	}

	var fileID, speedFileID int64
	var percent, speedPercent float64
	if err := appDB.QueryRow(`
		SELECT file_id, percent, speed_file_id, speed_reader_percent
		FROM reading_progress WHERE book_id = 1 AND owner_user_id = 1
	`).Scan(&fileID, &percent, &speedFileID, &speedPercent); err != nil {
		t.Fatalf("load reading summary: %v", err)
	}
	if fileID != 11 || speedFileID != 11 {
		t.Fatalf("resume targets = standard %d, speed %d; want 11", fileID, speedFileID)
	}
	if percent != 48 || speedPercent != 22 {
		t.Fatalf("starting alternate files reset summary progress to standard=%v speed=%v", percent, speedPercent)
	}
}

func TestReadingPositionIgnoresIncompleteZeroPageClobber(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	sessionID, _ := startPositionSession(t, 10, "standard", "pdf")

	firstSave := savePosition(t, sessionID, 1, 0, 44.3537, false)
	if firstSave.Code != http.StatusOK {
		t.Fatalf("seed save status = %d: %s", firstSave.Code, firstSave.Body.String())
	}

	clobber := httptest.NewRecorder()
	body := `{
		"client_sequence":2,
		"base_revision":1,
		"reader_mode":"pdf",
		"percent":0,
		"locator":{"type":"pdf_page","page":1,"total_pages":1},
		"source_hash":"hash-one",
		"reached_end":false
	}`
	req := readingPositionRequest(
		http.MethodPut,
		fmt.Sprintf("/api/books/1/reading-sessions/%d/position", sessionID),
		body,
		map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)},
	)
	SaveReadingPositionHandler(clobber, req)
	if clobber.Code != http.StatusOK {
		t.Fatalf("clobber status = %d: %s", clobber.Code, clobber.Body.String())
	}

	var percent float64
	var page int64
	if err := appDB.QueryRow(`
		SELECT percent, json_extract(locators_json, '$.pdf.locator.page')
		FROM reading_position WHERE book_id = 1 AND owner_user_id = 1
	`).Scan(&percent, &page); err != nil {
		t.Fatalf("load position: %v", err)
	}
	if percent < 44 || page != 228 {
		t.Fatalf("incomplete resume clobber overwrote progress: percent=%v page=%d", percent, page)
	}

	home := httptest.NewRecorder()
	homeBody := `{
		"client_sequence":3,
		"base_revision":1,
		"reader_mode":"pdf",
		"percent":0,
		"locator":{"type":"pdf_page","page":1,"total_pages":736},
		"source_hash":"hash-one",
		"reached_end":false
	}`
	homeReq := readingPositionRequest(
		http.MethodPut,
		fmt.Sprintf("/api/books/1/reading-sessions/%d/position", sessionID),
		homeBody,
		map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)},
	)
	SaveReadingPositionHandler(home, homeReq)
	if home.Code != http.StatusOK {
		t.Fatalf("explicit start-of-book save status = %d: %s", home.Code, home.Body.String())
	}
	if err := appDB.QueryRow(`
		SELECT percent, json_extract(locators_json, '$.pdf.locator.page')
		FROM reading_position WHERE book_id = 1 AND owner_user_id = 1
	`).Scan(&percent, &page); err != nil {
		t.Fatalf("load home position: %v", err)
	}
	if percent != 0 || page != 1 {
		t.Fatalf("explicit page 1 save rejected: percent=%v page=%d", percent, page)
	}
}

func TestReadingPositionRejectsSupersededAndOutOfOrderSessions(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	firstSession, _ := startPositionSession(t, 10, "standard", "pdf")

	firstSave := savePosition(t, firstSession, 1, 0, 31, false)
	if firstSave.Code != http.StatusOK {
		t.Fatalf("first save status = %d: %s", firstSave.Code, firstSave.Body.String())
	}

	duplicate := savePosition(t, firstSession, 1, 1, 31, false)
	if duplicate.Code != http.StatusOK {
		t.Fatalf("idempotent retry status = %d: %s", duplicate.Code, duplicate.Body.String())
	}

	secondSession, position := startPositionSession(t, 10, "standard", "pdf")
	if position.Revision != 1 {
		t.Fatalf("new session revision = %d, want 1", position.Revision)
	}
	staleSave := savePosition(t, firstSession, 2, 1, 32, false)
	if staleSave.Code != http.StatusConflict || !strings.Contains(staleSave.Body.String(), "session_superseded") {
		t.Fatalf("stale save = %d: %s", staleSave.Code, staleSave.Body.String())
	}

	newSave := savePosition(t, secondSession, 1, 1, 32, false)
	if newSave.Code != http.StatusOK {
		t.Fatalf("new authoritative save = %d: %s", newSave.Code, newSave.Body.String())
	}
	olderSequence := savePosition(t, secondSession, 0, 2, 33, false)
	if olderSequence.Code != http.StatusBadRequest {
		t.Fatalf("invalid sequence status = %d, want 400", olderSequence.Code)
	}
}

func TestReadingSessionActivityIsCumulativeAndIdempotent(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	sessionID, _ := startPositionSession(t, 10, "standard", "pdf")
	mustExec(t, `UPDATE reading_session SET started_at = ? WHERE id = ?`, time.Now().Add(-2*time.Minute).Unix(), sessionID)

	for _, seconds := range []int64{30, 30, 20, 45} {
		response := updateSessionActivity(t, sessionID, seconds)
		if response.Code != http.StatusOK {
			t.Fatalf("activity update %d status = %d: %s", seconds, response.Code, response.Body.String())
		}
	}

	var activeSeconds int64
	if err := appDB.QueryRow(`SELECT active_seconds FROM reading_session WHERE id = ?`, sessionID).Scan(&activeSeconds); err != nil {
		t.Fatalf("load active seconds: %v", err)
	}
	if activeSeconds != 45 {
		t.Fatalf("active seconds = %d, want 45", activeSeconds)
	}

	recorder := httptest.NewRecorder()
	req := readingPositionRequest(
		http.MethodPut,
		fmt.Sprintf("/api/books/1/reading-sessions/%d", sessionID),
		`{"active_seconds":60}`,
		map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)},
	)
	EndReadingPositionSessionHandler(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("end session status = %d: %s", recorder.Code, recorder.Body.String())
	}
	if err := appDB.QueryRow(`SELECT active_seconds FROM reading_session WHERE id = ?`, sessionID).Scan(&activeSeconds); err != nil {
		t.Fatalf("load ended active seconds: %v", err)
	}
	if activeSeconds != 60 {
		t.Fatalf("ended active seconds = %d, want 60", activeSeconds)
	}

	response := updateSessionActivity(t, sessionID, 75)
	if response.Code != http.StatusConflict {
		t.Fatalf("ended activity update status = %d, want 409", response.Code)
	}
}

func TestFinishedPersistsAndUnreadClearsEveryPosition(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	sessionID, _ := startPositionSession(t, 10, "standard", "pdf")
	finished := savePosition(t, sessionID, 1, 0, 100, true)
	if finished.Code != http.StatusOK {
		t.Fatalf("finish save status = %d: %s", finished.Code, finished.Body.String())
	}
	backtrack := savePosition(t, sessionID, 2, 1, 31, false)
	if backtrack.Code != http.StatusOK {
		t.Fatalf("backtrack save status = %d: %s", backtrack.Code, backtrack.Body.String())
	}

	var status string
	if err := appDB.QueryRow(`SELECT status FROM reading_progress WHERE book_id = 1 AND owner_user_id = 1`).Scan(&status); err != nil {
		t.Fatalf("load status: %v", err)
	}
	if status != "finished" {
		t.Fatalf("status = %q, want finished", status)
	}

	mustExec(t, `UPDATE reading_progress SET status = 'unread' WHERE book_id = 1 AND owner_user_id = 1`)
	var count int
	if err := appDB.QueryRow(`SELECT COUNT(*) FROM reading_position WHERE book_id = 1 AND owner_user_id = 1`).Scan(&count); err != nil {
		t.Fatalf("count positions: %v", err)
	}
	if count != 0 {
		t.Fatalf("positions after unread = %d, want 0", count)
	}
	var percent, speedPercent float64
	var fileID any
	if err := appDB.QueryRow(`
		SELECT percent, COALESCE(speed_reader_percent, 0), file_id
		FROM reading_progress WHERE book_id = 1 AND owner_user_id = 1
	`).Scan(&percent, &speedPercent, &fileID); err != nil {
		t.Fatalf("load reset summary: %v", err)
	}
	if percent != 0 || speedPercent != 0 || fileID != nil {
		t.Fatalf("reset summary percent=%v speed=%v file=%v", percent, speedPercent, fileID)
	}
}

func TestComicFirstPageCheckpointAppearsInContinueReadingAfterClose(t *testing.T) {
	setupReadingPositionHandlerTestDB(t)
	mustExec(t, `UPDATE book_file SET format = 'cbz' WHERE id = 10`)
	sessionID, _ := startPositionSession(t, 10, "standard", "comic")
	body := `{"client_sequence":1,"base_revision":0,"reader_mode":"comic","percent":0,"locator":{"type":"comic_page","page":1,"total_pages":185},"source_hash":"hash-one","reached_end":false}`
	recorder := httptest.NewRecorder()
	SaveReadingPositionHandler(recorder, readingPositionRequest(http.MethodPut, "/position", body, map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("first page checkpoint: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	EndReadingPositionSessionHandler(recorder, readingPositionRequest(http.MethodPut, "/end", `{}`, map[string]string{"bookID": "1", "sessionID": fmt.Sprint(sessionID)}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("close session: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	getBooksHandler(recorder, requestWithUser("/api/books?status=reading&standard_progress=true&include_total=false", &AppUser{ID: 1}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("continue reading: %d %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Books []dashboardBookResponse `json:"books"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Books) != 1 || response.Books[0].ID != 1 || response.Books[0].Percent != 0 {
		t.Fatalf("first page missing or percentage changed: %+v", response.Books)
	}
}
