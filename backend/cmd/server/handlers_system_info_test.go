package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetSystemInfoHandlerReturnsStats(t *testing.T) {
	setupShelfHandlerTestDB(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/settings/system-info", nil)
	req = req.WithContext(authContextWithUser(req.Context(), &AppUser{
		ID:          1,
		Permissions: []string{PermissionManageLibraries},
	}))

	getSystemInfoHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var info systemInfoResponse
	if err := json.NewDecoder(rec.Body).Decode(&info); err != nil {
		t.Fatalf("decode system info: %v", err)
	}
	if info.GoVersion == "" || info.OSArch == "" {
		t.Fatalf("missing runtime metadata: %+v", info)
	}
	if info.LibraryCount != 2 || info.CollectionCount != 2 || info.BookCount != 2 {
		t.Fatalf("counts = libs:%d cols:%d books:%d, want 2, 2, 2", info.LibraryCount, info.CollectionCount, info.BookCount)
	}
}
