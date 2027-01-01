package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestThemeAndNotificationPreferenceHandlers(t *testing.T) {
	setupShelfHandlerTestDB(t)

	// Initially unset -> null
	rec := httptest.NewRecorder()
	getThemeSettingsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/theme", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET theme status = %d, want 200", rec.Code)
	}
	var themeResp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &themeResp); err != nil {
		t.Fatalf("decode GET theme: %v", err)
	}
	if themeResp["theme"] != nil {
		t.Fatalf("initial theme = %#v, want nil", themeResp["theme"])
	}

	// Save theme
	themeBody := `{"theme":{"primary":"teal","surface":"darker","updatedAt":12345,"appearance":{"glowEnabled":false}}}`
	rec = httptest.NewRecorder()
	updateThemeSettingsHandler(rec, httptest.NewRequest(http.MethodPut, "/api/settings/theme", bytes.NewBufferString(themeBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT theme status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Read back theme
	rec = httptest.NewRecorder()
	getThemeSettingsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/theme", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET theme after PUT status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &themeResp); err != nil {
		t.Fatalf("decode GET theme after PUT: %v", err)
	}
	savedTheme, ok := themeResp["theme"].(map[string]interface{})
	if !ok || savedTheme["primary"] != "teal" || savedTheme["surface"] != "darker" {
		t.Fatalf("saved theme = %#v, want primary=teal surface=darker", themeResp["theme"])
	}

	// Save notification preferences
	prefsBody := `{"preferences":{"visualIndicator":false,"updatedAt":54321,"events":{"appNotifications":true,"completedJobs":false,"authEvents":true,"appEvents":false}}}`
	rec = httptest.NewRecorder()
	updateNotificationPreferencesHandler(rec, httptest.NewRequest(http.MethodPut, "/api/settings/notifications", bytes.NewBufferString(prefsBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT notifications status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Read back notification preferences
	rec = httptest.NewRecorder()
	getNotificationPreferencesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/notifications", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET notifications status = %d", rec.Code)
	}
	var prefsResp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &prefsResp); err != nil {
		t.Fatalf("decode GET notifications: %v", err)
	}
	savedPrefs, ok := prefsResp["preferences"].(map[string]interface{})
	if !ok || savedPrefs["visualIndicator"] != false {
		t.Fatalf("saved preferences = %#v, want visualIndicator=false", prefsResp["preferences"])
	}
}

func TestSidebarDividersHandlers(t *testing.T) {
	setupShelfHandlerTestDB(t)

	// Initially unset -> null
	rec := httptest.NewRecorder()
	getSidebarDividersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/sidebar-dividers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sidebar-dividers status = %d, want 200", rec.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode initial GET sidebar-dividers: %v", err)
	}
	if resp["dividers"] != nil {
		t.Fatalf("initial dividers = %#v, want nil", resp["dividers"])
	}

	// Reject malformed / missing dividers payload
	rec = httptest.NewRecorder()
	updateSidebarDividersHandler(rec, httptest.NewRequest(http.MethodPut, "/api/settings/sidebar-dividers", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty payload status = %d, want 400", rec.Code)
	}

	// Save dividers
	body := `{"dividers":{"libraries":[{"id":"d1","label":"Comics","beforeId":2}],"audio":[],"collections":[{"id":"d2","label":"","beforeId":null}]}}`
	rec = httptest.NewRecorder()
	updateSidebarDividersHandler(rec, httptest.NewRequest(http.MethodPut, "/api/settings/sidebar-dividers", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT sidebar-dividers status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Read back dividers
	rec = httptest.NewRecorder()
	getSidebarDividersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/sidebar-dividers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sidebar-dividers after PUT status = %d", rec.Code)
	}
	resp = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode GET sidebar-dividers after PUT: %v", err)
	}
	saved, ok := resp["dividers"].(map[string]interface{})
	if !ok {
		t.Fatalf("saved dividers = %#v, want map", resp["dividers"])
	}
	libs, ok := saved["libraries"].([]interface{})
	if !ok || len(libs) != 1 {
		t.Fatalf("saved libraries dividers = %#v, want len 1", saved["libraries"])
	}
	cols, ok := saved["collections"].([]interface{})
	if !ok || len(cols) != 1 {
		t.Fatalf("saved collections dividers = %#v, want len 1", saved["collections"])
	}
}

func TestGetReadingHistoryFiltersAndPagination(t *testing.T) {
	setupShelfHandlerTestDB(t)

	userID := int64(1)
	now := time.Now().Unix()

	for _, b := range []struct {
		id    int64
		title string
	}{
		{100, "Dune Messiah"},
		{101, "Nmap Network Scanning"},
		{102, "Hellboy Omnibus"},
	} {
		insertShelfTestBook(t, b.id, 1, userID, b.title, "reading", false)
	}

	sessions := []struct {
		bookID     int64
		startedAt  int64
		readerType string
	}{
		{100, now - 100, "normal"},
		{101, now - 200, "pdf"},
		{102, now - 300, "cbx"},
		{100, now - 60*86400, "epub"}, // 60 days ago
	}
	for _, s := range sessions {
		if _, err := appDB.Exec(`INSERT INTO reading_session (book_id, owner_user_id, started_at, reader_type, active_seconds, activity_tracked) VALUES (?, ?, ?, ?, 120, 1)`, s.bookID, userID, s.startedAt, s.readerType); err != nil {
			t.Fatalf("insert session: %v", err)
		}
	}

	reqWithUser := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		return req.WithContext(authContextWithUser(req.Context(), &AppUser{
			ID:          userID,
			Username:    "owner",
			Permissions: []string{PermissionManageLibraries},
		}))
	}

	// Default non-paginated array returns last 30 days (3 items)
	rec := httptest.NewRecorder()
	GetReadingHistoryHandler(rec, reqWithUser("/api/history"))
	if rec.Code != http.StatusOK {
		t.Fatalf("default history status = %d: %s", rec.Code, rec.Body.String())
	}
	var rawList []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawList); err != nil {
		t.Fatalf("decode default history: %v", err)
	}
	if len(rawList) != 3 {
		t.Fatalf("default history len = %d, want 3", len(rawList))
	}

	// Paginated with days=all & reader_type=epub matches both 'epub' and legacy 'normal'
	rec = httptest.NewRecorder()
	GetReadingHistoryHandler(rec, reqWithUser("/api/history?paginated=1&days=all&reader_type=epub&q=dune&limit=1&offset=0"))
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered paginated history status = %d: %s", rec.Code, rec.Body.String())
	}
	var paged struct {
		Items   []map[string]interface{} `json:"items"`
		Total   int                      `json:"total"`
		HasMore bool                     `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &paged); err != nil {
		t.Fatalf("decode paged history: %v", err)
	}
	if paged.Total != 2 || len(paged.Items) != 1 || !paged.HasMore {
		t.Fatalf("paged result = %+v, want total=2 len=1 has_more=true", paged)
	}
}
