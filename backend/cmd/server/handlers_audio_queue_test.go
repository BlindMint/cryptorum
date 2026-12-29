package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func setupAudioQueueTestDB(t *testing.T) {
	t.Helper()
	setupReadingPositionHandlerTestDB(t)
	mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (1, 'Test Audio', '["Narrator"]', 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (12, 1, '/library/test.mp3', 'mp3', 1000, 'audio-one', 100, 1)`)
}

func decodeAudioQueueResponse(t *testing.T, recorder *httptest.ResponseRecorder) audioQueueResponse {
	t.Helper()
	var response audioQueueResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode queue response: %v", err)
	}
	return response
}

func TestAudioQueueAddSelectAndClear(t *testing.T) {
	setupAudioQueueTestDB(t)

	add := httptest.NewRecorder()
	AddAudioQueueItemHandler(add, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", `{"book_id":1,"make_current":true}`, nil))
	if add.Code != http.StatusCreated {
		t.Fatalf("add status = %d: %s", add.Code, add.Body.String())
	}
	queue := decodeAudioQueueResponse(t, add)
	if len(queue.Items) != 1 || queue.Items[0].FileID != 12 || queue.Items[0].Title != "Test Audio" {
		t.Fatalf("unexpected queue: %+v", queue)
	}
	if queue.CurrentItemID == nil || *queue.CurrentItemID != queue.Items[0].ID {
		t.Fatalf("current item = %v, want %d", queue.CurrentItemID, queue.Items[0].ID)
	}

	clear := httptest.NewRecorder()
	ClearAudioQueueHandler(clear, readingPositionRequest(http.MethodDelete, "/api/audio/queue", "", nil))
	if clear.Code != http.StatusOK {
		t.Fatalf("clear status = %d: %s", clear.Code, clear.Body.String())
	}
	queue = decodeAudioQueueResponse(t, clear)
	if len(queue.Items) != 0 || queue.CurrentItemID != nil {
		t.Fatalf("queue not cleared: %+v", queue)
	}
}

func TestAudioQueueRejectsNonAudioFile(t *testing.T) {
	setupAudioQueueTestDB(t)
	recorder := httptest.NewRecorder()
	AddAudioQueueItemHandler(recorder, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", `{"book_id":1,"file_id":10}`, nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
}

func TestAudioQueueReorderValidatesCompleteOrder(t *testing.T) {
	setupAudioQueueTestDB(t)
	mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (2, 1, 100, 100, 1)`)
	mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (2, 'Second Audio', '[]', 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (20, 2, '/library/second.m4b', 'm4b', 1000, 'audio-two', 100, 1)`)

	for _, body := range []string{`{"book_id":1,"file_id":12}`, `{"book_id":2,"file_id":20}`} {
		recorder := httptest.NewRecorder()
		AddAudioQueueItemHandler(recorder, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", body, nil))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("add status = %d: %s", recorder.Code, recorder.Body.String())
		}
	}

	getRecorder := httptest.NewRecorder()
	GetAudioQueueHandler(getRecorder, readingPositionRequest(http.MethodGet, "/api/audio/queue", "", nil))
	queue := decodeAudioQueueResponse(t, getRecorder)
	body := `{"item_ids":[` + jsonNumber(queue.Items[1].ID) + `,` + jsonNumber(queue.Items[0].ID) + `]}`
	reorder := httptest.NewRecorder()
	ReorderAudioQueueHandler(reorder, readingPositionRequest(http.MethodPut, "/api/audio/queue/reorder", body, nil))
	if reorder.Code != http.StatusOK {
		t.Fatalf("reorder status = %d: %s", reorder.Code, reorder.Body.String())
	}
	reordered := decodeAudioQueueResponse(t, reorder)
	if reordered.Items[0].BookID != 2 || reordered.Items[1].BookID != 1 {
		t.Fatalf("unexpected reordered queue: %+v", reordered.Items)
	}

	selectCurrent := httptest.NewRecorder()
	SetAudioQueueCurrentHandler(selectCurrent, readingPositionRequest(http.MethodPut, "/api/audio/queue/current", `{"item_id":`+jsonNumber(reordered.Items[0].ID)+`}`, nil))
	if selectCurrent.Code != http.StatusOK {
		t.Fatalf("set current status = %d: %s", selectCurrent.Code, selectCurrent.Body.String())
	}
	removeCurrent := httptest.NewRecorder()
	DeleteAudioQueueItemHandler(removeCurrent, readingPositionRequest(http.MethodDelete, "/api/audio/queue/items/"+jsonNumber(reordered.Items[0].ID), "", map[string]string{"itemID": jsonNumber(reordered.Items[0].ID)}))
	if removeCurrent.Code != http.StatusOK {
		t.Fatalf("remove current status = %d: %s", removeCurrent.Code, removeCurrent.Body.String())
	}
	afterRemove := decodeAudioQueueResponse(t, removeCurrent)
	if len(afterRemove.Items) != 1 || afterRemove.CurrentItemID == nil || *afterRemove.CurrentItemID != afterRemove.Items[0].ID {
		t.Fatalf("queue did not advance after removing current item: %+v", afterRemove)
	}

	invalid := httptest.NewRecorder()
	ReorderAudioQueueHandler(invalid, readingPositionRequest(http.MethodPut, "/api/audio/queue/reorder", `{"item_ids":[]}`, nil))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("incomplete order status = %d, want %d", invalid.Code, http.StatusBadRequest)
	}
}

func TestAudioQueueBulkAddSkipsNonAudioAndDuplicates(t *testing.T) {
	setupAudioQueueTestDB(t)
	mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (2, 1, 100, 100, 1), (3, 1, 100, 100, 1)`)
	mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (2, 'Second Audio', '[]', 1), (3, 'Text Book', '[]', 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (13, 1, '/library/test2.mp3', 'mp3', 1000, 'audio-one-part-two', 100, 1), (20, 2, '/library/second.m4b', 'm4b', 1000, 'audio-two', 100, 1), (30, 3, '/library/text.epub', 'epub', 1000, 'text-three', 100, 1)`)

	recorder := httptest.NewRecorder()
	AddAudioQueueItemsBulkHandler(recorder, readingPositionRequest(http.MethodPost, "/api/audio/queue/items/bulk", `{"book_ids":[1,2,3,2]}`, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("bulk add status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var response audioQueueBulkResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode bulk response: %v", err)
	}
	if response.AddedCount != 3 || response.SkippedCount != 2 || len(response.Items) != 3 {
		t.Fatalf("unexpected bulk response: %+v", response)
	}
	if response.Items[0].FileID != 12 || response.Items[1].FileID != 13 || response.Items[2].FileID != 20 {
		t.Fatalf("multi-file audio order = %+v", response.Items)
	}
	if response.CurrentItemID == nil || *response.CurrentItemID != response.Items[0].ID {
		t.Fatalf("bulk add did not select the first audio item: %+v", response)
	}
}

func TestAudioQueuePlayNextMovesExistingItem(t *testing.T) {
	setupAudioQueueTestDB(t)
	mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (2, 1, 100, 100, 1), (3, 1, 100, 100, 1)`)
	mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (2, 'Second Audio', '[]', 1), (3, 'Third Audio', '[]', 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (20, 2, '/library/second.mp3', 'mp3', 1000, 'audio-two', 100, 1), (30, 3, '/library/third.mp3', 'mp3', 1000, 'audio-three', 100, 1)`)

	for index, body := range []string{`{"book_id":1,"file_id":12,"make_current":true}`, `{"book_id":2,"file_id":20}`, `{"book_id":3,"file_id":30}`} {
		recorder := httptest.NewRecorder()
		AddAudioQueueItemHandler(recorder, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", body, nil))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("add %d status = %d: %s", index, recorder.Code, recorder.Body.String())
		}
	}

	move := httptest.NewRecorder()
	AddAudioQueueItemHandler(move, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", `{"book_id":3,"file_id":30,"placement":"next"}`, nil))
	if move.Code != http.StatusCreated {
		t.Fatalf("move status = %d: %s", move.Code, move.Body.String())
	}
	queue := decodeAudioQueueResponse(t, move)
	if len(queue.Items) != 3 || queue.Items[0].BookID != 1 || queue.Items[1].BookID != 3 || queue.Items[2].BookID != 2 {
		t.Fatalf("play-next order = %+v", queue.Items)
	}
}

func TestAudioQueueAllowsExplicitDuplicate(t *testing.T) {
	setupAudioQueueTestDB(t)

	for _, body := range []string{
		`{"book_id":1,"file_id":12}`,
		`{"book_id":1,"file_id":12,"allow_duplicate":true}`,
	} {
		recorder := httptest.NewRecorder()
		AddAudioQueueItemHandler(recorder, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", body, nil))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("add status = %d: %s", recorder.Code, recorder.Body.String())
		}
	}

	getRecorder := httptest.NewRecorder()
	GetAudioQueueHandler(getRecorder, readingPositionRequest(http.MethodGet, "/api/audio/queue", "", nil))
	queue := decodeAudioQueueResponse(t, getRecorder)
	if len(queue.Items) != 2 || queue.Items[0].FileID != 12 || queue.Items[1].FileID != 12 || queue.Items[0].ID == queue.Items[1].ID {
		t.Fatalf("expected two distinct queue entries for the same file: %+v", queue.Items)
	}
}

func TestDeleteLastCurrentAudioQueueItemSelectsPrevious(t *testing.T) {
	setupAudioQueueTestDB(t)
	mustExec(t, `INSERT INTO book (id, library_id, added_at, last_scanned, owner_user_id) VALUES (2, 1, 100, 100, 1)`)
	mustExec(t, `INSERT INTO book_metadata (book_id, title, authors, owner_user_id) VALUES (2, 'Second Audio', '[]', 1)`)
	mustExec(t, `INSERT INTO book_file (id, book_id, path, format, size, hash, last_modified, owner_user_id) VALUES (20, 2, '/library/second.mp3', 'mp3', 1000, 'audio-two', 100, 1)`)

	firstRec := httptest.NewRecorder()
	AddAudioQueueItemHandler(firstRec, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", `{"book_id":1,"file_id":12}`, nil))
	if firstRec.Code != http.StatusCreated {
		t.Fatalf("add first status = %d: %s", firstRec.Code, firstRec.Body.String())
	}

	secondRec := httptest.NewRecorder()
	AddAudioQueueItemHandler(secondRec, readingPositionRequest(http.MethodPost, "/api/audio/queue/items", `{"book_id":2,"file_id":20,"make_current":true}`, nil))
	if secondRec.Code != http.StatusCreated {
		t.Fatalf("add second status = %d: %s", secondRec.Code, secondRec.Body.String())
	}
	queue := decodeAudioQueueResponse(t, secondRec)
	if len(queue.Items) != 2 || queue.CurrentItemID == nil || *queue.CurrentItemID != queue.Items[1].ID {
		t.Fatalf("expected second item to be current: %+v", queue)
	}

	firstID := queue.Items[0].ID
	lastID := queue.Items[1].ID
	delRec := httptest.NewRecorder()
	DeleteAudioQueueItemHandler(delRec, readingPositionRequest(http.MethodDelete, "/api/audio/queue/items/"+jsonNumber(lastID), "", map[string]string{"itemID": jsonNumber(lastID)}))
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", delRec.Code, delRec.Body.String())
	}
	after := decodeAudioQueueResponse(t, delRec)
	if after.CurrentItemID == nil || *after.CurrentItemID != firstID {
		t.Fatalf("expected current_item_id=%d after deleting last current item, got %v", firstID, after.CurrentItemID)
	}
}

func jsonNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}
