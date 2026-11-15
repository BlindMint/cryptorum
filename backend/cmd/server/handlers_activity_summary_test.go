package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestActivitySummariesOmitReportsButKeepJobDetails(t *testing.T) {
	setupExplicitBulkTest(t)
	payload := `{"library_id":1,"library_name":"Comics","paths":["` + strings.Repeat("p", 1<<20) + `"]}`
	result := `{"items":[{"path":"` + strings.Repeat("r", 1<<20) + `"}]}`
	mustExec(t, `INSERT INTO metadata_job (id,job_type,title,status,payload_json,result_json,total_items,completed_items,failed_items,created_at,completed_at) VALUES (1,'library_scan','Scan','completed',?,?,6,5,1,1,2)`, payload, result)
	for _, endpoint := range []string{"/api/jobs?summary=1", "/api/notifications?summary=1"} {
		rec := httptest.NewRecorder()
		req := requestWithUser(endpoint, &AppUser{ID: 1, IsAdmin: true})
		if strings.HasPrefix(endpoint, "/api/jobs") {
			ListJobsHandler(rec, req)
		} else {
			ListNotificationsHandler(rec, req)
		}
		if rec.Code != 200 || rec.Body.Len() > 3000 {
			t.Fatalf("summary %s: status=%d bytes=%d", endpoint, rec.Code, rec.Body.Len())
		}
		var jobs []AdminJob
		if strings.HasPrefix(endpoint, "/api/jobs") {
			if err := json.Unmarshal(rec.Body.Bytes(), &jobs); err != nil {
				t.Fatal(err)
			}
		} else {
			var feed struct {
				Items []struct {
					Job *AdminJob `json:"job"`
				} `json:"items"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
				t.Fatal(err)
			}
			for _, item := range feed.Items {
				if item.Job != nil {
					jobs = append(jobs, *item.Job)
				}
			}
		}
		if len(jobs) != 1 || jobs[0].ID != 1 || jobs[0].CompletedItems != 5 || jobs[0].FailedItems != 1 || jobs[0].Status != "completed" || len(jobs[0].Result) > 0 {
			t.Fatalf("incorrect summaries: %+v", jobs)
		}
		var header struct {
			LibraryID   int64    `json:"library_id"`
			LibraryName string   `json:"library_name"`
			Paths       []string `json:"paths"`
		}
		if err := json.Unmarshal(jobs[0].Payload, &header); err != nil {
			t.Fatal(err)
		}
		if header.LibraryID != 1 || header.LibraryName != "Comics" || len(header.Paths) > 0 {
			t.Fatalf("summary lost library identity or included file paths: %+v", header)
		}
	}
	summary := httptest.NewRecorder()
	router := chi.NewRouter()
	router.Get("/api/jobs/{jobID}", GetJobHandler)
	router.ServeHTTP(summary, requestWithUser("/api/jobs/1?summary=1", &AppUser{ID: 1, IsAdmin: true}))
	if summary.Code != 200 || summary.Body.Len() > 1000 {
		t.Fatalf("individual summary bytes=%d status=%d", summary.Body.Len(), summary.Code)
	}

	for _, endpoint := range []string{"/api/jobs", "/api/notifications", "/api/jobs/1"} {
		rec := httptest.NewRecorder()
		req := requestWithUser(endpoint, &AppUser{ID: 1, IsAdmin: true})
		if endpoint == "/api/jobs/1" {
			router := chi.NewRouter()
			router.Get("/api/jobs/{jobID}", GetJobHandler)
			router.ServeHTTP(rec, req)
		} else if endpoint == "/api/jobs" {
			ListJobsHandler(rec, req)
		} else {
			ListNotificationsHandler(rec, req)
		}
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), strings.Repeat("r", 100)) || !strings.Contains(rec.Body.String(), strings.Repeat("p", 100)) {
			t.Fatalf("full details missing from %s: %d", endpoint, rec.Code)
		}
	}
}

func TestJobActivityUsesCreatedTimeIndex(t *testing.T) {
	setupExplicitBulkTest(t)
	rows, err := appDB.Query(`EXPLAIN QUERY PLAN SELECT id FROM metadata_job ORDER BY created_at DESC LIMIT 20`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	indexed := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "TEMP B-TREE") {
			t.Fatal("activity query sorts job reports")
		}
		indexed = indexed || strings.Contains(detail, "idx_metadata_job_created_at")
	}
	if !indexed {
		t.Fatal("activity query did not use chronological index")
	}
}
